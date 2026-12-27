import SwiftUI

/// The inbox, the way Linear has it: one row for each task that the person
/// follows, with its latest activity. A tap opens the task and reads the row;
/// a swipe reads, snoozes or deletes it.
struct InboxView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase
    @State private var path: [InboxRoute] = []
    @State private var onlyNeedsInput = false
    @State private var snoozing: InboxItem?
    private let folded = FoldedInboxGroups()

    private var inbox: InboxStore { store.inbox }

    private var rows: [InboxItem] { onlyNeedsInput ? inbox.needsInput : inbox.items }

    /// What waits for the person's decision or answer first, closed work
    /// last, the other activity between them. Inside a group the newest come
    /// first, and the snoozed rows last.
    private var groups: [(group: InboxGroup, items: [InboxItem])] {
        let rows = rows
        return InboxGroup.allCases.compactMap { group in
            let items = rows.filter { $0.group == group }
            guard !items.isEmpty else { return nil }
            return (group, items.filter { !$0.isSnoozed } + items.filter(\.isSnoozed))
        }
    }

    var body: some View {
        NavigationStack(path: $path) {
            content
                .background(Theme.background.ignoresSafeArea())
                .navigationTitle(onlyNeedsInput ? "Needs you" : "Inbox")
                .navigationBarTitleDisplayMode(.large)
                .toolbar { toolbarContent }
                .navigationDestination(for: InboxRoute.self) { route in
                    RoomView(taskId: route.taskId) { store.data.taskChanged($0) }.hidesTabBar()
                }
                .confirmationDialog("Snooze until", isPresented: snoozeDialog, titleVisibility: .visible,
                                    presenting: snoozing) { item in
                    ForEach(InboxStore.snoozeOptions(), id: \.label) { option in
                        Button(option.label) { act { await inbox.snooze(item, until: option.until) } }
                    }
                }
        }
        // Reads the inbox while it shows, every 30 seconds, for new activity.
        .task(id: scenePhase) {
            guard scenePhase == .active else { return }
            while !_Concurrency.Task.isCancelled {
                await inbox.load()
                try? await _Concurrency.Task.sleep(for: .seconds(30))
            }
        }
        .onChange(of: inbox.showSnoozed) { _, _ in act { await inbox.load() } }
        // A tap on a push opens its task.
        .task(id: inbox.requestedTaskId) {
            guard let id = inbox.requestedTaskId else { return }
            inbox.requestedTaskId = nil
            path = [InboxRoute(taskId: id)]
        }
    }

    private var snoozeDialog: Binding<Bool> {
        Binding(get: { snoozing != nil }, set: { if !$0 { snoozing = nil } })
    }

    private func act(_ work: @escaping @MainActor () async -> Void) {
        _Concurrency.Task { await work() }
    }

    @ViewBuilder
    private var content: some View {
        if rows.isEmpty && !inbox.isLoading {
            ScrollView {
                if let error = inbox.errorMessage {
                    ErrorBanner(message: error) { inbox.errorMessage = nil }
                        .padding(.vertical, 8)
                }
                EmptyStateView(
                    icon: "tray",
                    title: onlyNeedsInput ? "Nothing needs you" : "You're all caught up",
                    message: onlyNeedsInput
                        ? "When an agent waits for your decision or answer, the issue shows here."
                        : "Activity on the issues you created, are assigned to or commented on shows here."
                )
                .padding(.top, 80)
            }
            .refreshable { await inbox.load() }
        } else {
            List {
                if let error = inbox.errorMessage {
                    ErrorBanner(message: error) { inbox.errorMessage = nil }
                        .listRowInsets(EdgeInsets())
                        .listRowBackground(Theme.background)
                        .listRowSeparator(.hidden)
                }
                ForEach(groups, id: \.group) { section in
                    Section {
                        if !folded.isFolded(section.group) {
                            ForEach(section.items) { item in
                                Button {
                                    path.append(InboxRoute(taskId: item.taskId))
                                    if item.isUnread { act { await inbox.setRead(item, true) } }
                                } label: {
                                    InboxRow(item: item)
                                }
                                .buttonStyle(.plain)
                                .listRowInsets(EdgeInsets(top: 10, leading: 16, bottom: 10, trailing: 16))
                                .listRowBackground(Theme.background)
                                .listRowSeparator(.hidden)
                                .swipeActions(edge: .leading, allowsFullSwipe: true) {
                                    Button {
                                        act { await inbox.setRead(item, item.isUnread) }
                                    } label: {
                                        SwiftUI.Label(item.isUnread ? "Read" : "Unread",
                                                      systemImage: item.isUnread ? "envelope.open" : "envelope.badge")
                                    }
                                    .tint(Theme.accent)
                                }
                                .swipeActions(edge: .trailing, allowsFullSwipe: true) {
                                    Button(role: .destructive) {
                                        act { await inbox.archive(item) }
                                    } label: {
                                        SwiftUI.Label("Delete", systemImage: "trash")
                                    }
                                    Button {
                                        if item.isSnoozed {
                                            act { await inbox.snooze(item, until: nil) }
                                        } else {
                                            snoozing = item
                                        }
                                    } label: {
                                        SwiftUI.Label(item.isSnoozed ? "Unsnooze" : "Snooze", systemImage: "alarm")
                                    }
                                    .tint(Theme.warmAccent)
                                }
                                .contextMenu { menu(for: item) }
                            }
                        }
                    } header: {
                        InboxGroupHeader(
                            group: section.group,
                            count: section.items.count,
                            unread: section.items.filter(\.isUnread).count,
                            folded: folded.isFolded(section.group),
                            onToggle: { withAnimation(.snappy) { folded.toggle(section.group) } }
                        )
                    }
                }
            }
            .listStyle(.plain)
            // No gap between a group's last row and the next header.
            .listSectionSpacing(0)
            .environment(\.defaultMinListHeaderHeight, 0)
            .scrollContentBackground(.hidden)
            .refreshable { await inbox.load() }
        }
    }

    @ViewBuilder
    private func menu(for item: InboxItem) -> some View {
        Button {
            act { await inbox.setRead(item, item.isUnread) }
        } label: {
            SwiftUI.Label(item.isUnread ? "Mark as read" : "Mark as unread",
                          systemImage: item.isUnread ? "envelope.open" : "envelope.badge")
        }
        if item.isSnoozed {
            Button {
                act { await inbox.snooze(item, until: nil) }
            } label: {
                SwiftUI.Label("Unsnooze", systemImage: "alarm")
            }
        } else {
            Menu {
                ForEach(InboxStore.snoozeOptions(), id: \.label) { option in
                    Button(option.label) { act { await inbox.snooze(item, until: option.until) } }
                }
            } label: {
                SwiftUI.Label("Snooze", systemImage: "alarm")
            }
        }
        Button {
            act { await inbox.unsubscribe(item) }
        } label: {
            SwiftUI.Label("Unsubscribe", systemImage: "bell.slash")
        }
        Button(role: .destructive) {
            act { await inbox.archive(item) }
        } label: {
            SwiftUI.Label("Delete", systemImage: "trash")
        }
    }

    @ToolbarContentBuilder
    private var toolbarContent: some ToolbarContent {
        ToolbarItem(placement: .topBarTrailing) {
            Menu {
                Picker("Show", selection: $onlyNeedsInput) {
                    SwiftUI.Label("All", systemImage: "tray").tag(false)
                    SwiftUI.Label("Needs you", systemImage: "exclamationmark.circle").tag(true)
                }
                Toggle(isOn: Binding(get: { inbox.showSnoozed }, set: { inbox.showSnoozed = $0 })) {
                    SwiftUI.Label("Show snoozed", systemImage: "alarm")
                }
                Divider()
                Button {
                    act { await inbox.readAll() }
                } label: {
                    SwiftUI.Label("Mark all as read", systemImage: "checkmark.circle")
                }
                Button(role: .destructive) {
                    act { await inbox.archiveRead() }
                } label: {
                    SwiftUI.Label("Delete all read", systemImage: "trash")
                }
            } label: {
                Image(systemName: "ellipsis")
            }
            .accessibilityLabel("Inbox options")
        }
    }
}

/// Which inbox groups are folded, kept across launches. Done starts folded.
struct FoldedInboxGroups: DynamicProperty {
    private static let key = "inbox.foldedGroups"

    @State private var overrides: [String: Bool] = Self.load()

    private static func load() -> [String: Bool] {
        guard let raw = UserDefaults.standard.string(forKey: key) else { return [:] }
        return (try? JSONDecoder().decode([String: Bool].self, from: Data(raw.utf8))) ?? [:]
    }

    func isFolded(_ group: InboxGroup) -> Bool {
        overrides[group.rawValue] ?? (group == .done)
    }

    func toggle(_ group: InboxGroup) {
        overrides[group.rawValue] = !isFolded(group)
        if let data = try? JSONEncoder().encode(overrides) {
            UserDefaults.standard.set(String(decoding: data, as: UTF8.self), forKey: Self.key)
        }
    }
}

/// The header of an inbox group, as the issue list has it: a tap folds it.
/// A folded group still says how many of its rows are unread.
private struct InboxGroupHeader: View {
    let group: InboxGroup
    let count: Int
    let unread: Int
    let folded: Bool
    let onToggle: () -> Void

    var body: some View {
        Button(action: onToggle) {
            HStack(spacing: 8) {
                Image(systemName: group.symbol)
                    .font(.system(size: 14, weight: .semibold))
                    .foregroundStyle(group.color)
                Text(group.title)
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1)
                Text("\(count)")
                    .font(.subheadline)
                    .monospacedDigit()
                    .foregroundStyle(Theme.textSecondary)
                Image(systemName: "chevron.right")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(Theme.textSecondary)
                    .rotationEffect(.degrees(folded ? 0 : 90))
                Spacer(minLength: 0)
                if folded && unread > 0 {
                    Text("\(unread) unread")
                        .font(.footnote)
                        .monospacedDigit()
                        .foregroundStyle(Theme.textSecondary)
                }
            }
            .frame(height: 36)
            .contentShape(Rectangle())
        }
        .buttonStyle(UndimmedButtonStyle())
        .accessibilityLabel("\(group.title), \(count) issues")
        .accessibilityValue(folded ? "Collapsed" : "Expanded")
        .textCase(nil)
        // One 36pt line, without the list's own padding above and below.
        .listRowInsets(EdgeInsets(top: 0, leading: 16, bottom: 0, trailing: 16))
    }
}

/// The task an inbox row opens.
struct InboxRoute: Hashable {
    let taskId: String
}

/// One row: the status of the task in front, the title of the task with the
/// time and the unread dot, and who did what under it.
private struct InboxRow: View {
    let item: InboxItem

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            InboxStatusIcon(item: item)
            VStack(alignment: .leading, spacing: 3) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(item.task.title)
                        .font(.body.weight(item.isUnread ? .medium : .regular))
                        .foregroundStyle(item.isUnread ? Theme.textPrimary : Theme.textSecondary)
                        .lineLimit(1)
                    Spacer(minLength: 4)
                    Text(timeLabel)
                        .font(.footnote)
                        .monospacedDigit()
                        .foregroundStyle(Theme.textSecondary)
                    Circle()
                        .fill(item.isUnread ? Theme.accent : .clear)
                        .frame(width: 8, height: 8)
                        .accessibilityLabel(item.isUnread ? "Unread" : "")
                        .accessibilityHidden(!item.isUnread)
                }
                (item.isSnoozed ? Text(Image(systemName: "alarm")) + Text(" ") : Text(""))
                    + Text(item.summary)
            }
            .font(.subheadline)
            .foregroundStyle(Theme.textSecondary)
            .lineLimit(2)
        }
        .contentShape(Rectangle())
    }

    private var timeLabel: String {
        if let until = item.snoozedUntil, let d = DateFormatting.date(from: until) {
            return d.formatted(.dateTime.month(.abbreviated).day().hour().minute())
        }
        return Self.shortAgo(item.sortAt)
    }

    /// A short time from now, as Linear shows it: 5m, 3h, 2d, 3w.
    static func shortAgo(_ iso: String) -> String {
        guard let d = DateFormatting.date(from: iso) else { return "" }
        let sec = max(0, Date().timeIntervalSince(d))
        let min = Int(sec / 60), hr = min / 60, day = hr / 24
        if min < 1 { return "now" }
        if min < 60 { return "\(min)m" }
        if hr < 24 { return "\(hr)h" }
        if day < 7 { return "\(day)d" }
        if day < 30 { return "\(day / 7)w" }
        if day < 365 { return "\(day / 30)mo" }
        return "\(day / 365)y"
    }
}

/// The status of the task of a row: a half filled amber ring when its agents
/// wait for the person, red when they failed, else the issue's status.
private struct InboxStatusIcon: View {
    let item: InboxItem

    var body: some View {
        let closed = item.task.status == .done || item.task.status == .canceled
        Group {
            if !closed && item.task.roomStatus == .needsInput {
                Image(systemName: "circle.righthalf.filled")
                    .font(.system(size: 17, weight: .medium))
                    .foregroundStyle(Theme.roomStatus(.needsInput))
                    .accessibilityLabel("Needs you")
            } else if !closed && item.task.roomStatus == .error {
                Image(systemName: "exclamationmark.circle")
                    .font(.system(size: 17, weight: .medium))
                    .foregroundStyle(Theme.roomStatus(.error))
                    .accessibilityLabel("Error")
            } else {
                StatusIcon(status: item.task.status, size: 17)
                    .accessibilityLabel(item.task.status.title)
            }
        }
        .frame(width: 20)
    }
}
