import SwiftUI
import PhotosUI
import QuickLook
import UniformTypeIdentifiers

/// The route of the room of a task in a navigation stack.
struct RoomRoute: Hashable {
    let taskId: String
}

/// A turn whose detail is open.
private struct TurnRef: Identifiable {
    let id: String
}

/// The room of one task: the timeline of the task, the decision that waits
/// for the person, and a composer. A tap on a turn opens the work of that turn.
struct RoomView: View {
    @Environment(AppStore.self) private var app
    @State private var store: RoomStore

    @State private var draft = ""
    @State private var openTurn: TurnRef?
    @State private var previewURL: URL?
    @State private var gallery: ImageGallery?
    @State private var linkingPR = false
    @State private var prURL = ""
    @State private var subTasksOpen = false
    @FocusState private var composerFocused: Bool

    init(taskId: String, onTaskChanged: @escaping (Task) -> Void = { _ in }) {
        _store = State(initialValue: RoomStore(taskId: taskId, onTaskChanged: onTaskChanged))
    }

    private var meId: String? {
        if case .authenticated(let user) = app.phase { return user.id }
        return nil
    }

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()
            if store.isLoading && store.task == nil {
                ProgressView().tint(Theme.textSecondary)
            } else {
                timeline
            }
        }
        .safeAreaInset(edge: .bottom) { footer }
        .navigationTitle(store.task?.identifier ?? "Room")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) { stateMenu }
        }
        .task { await store.load() }
        .task { await store.listen() }
        .refreshable { await store.refresh() }
        .onChange(of: store.sessionExpired) { _, expired in
            if expired { _Concurrency.Task { await app.handleUnauthorized() } }
        }
        .sheet(item: $openTurn) { turn in
            TurnDetailView(store: store, jobId: turn.id)
        }
        .quickLookPreview($previewURL)
        .fullScreenCover(item: $gallery) { gallery in
            ImageViewer(sources: gallery.sources, start: gallery.start)
        }
        .alert("Link a pull request", isPresented: $linkingPR) {
            TextField("https://github.com/owner/repo/pull/1", text: $prURL)
                .textInputAutocapitalization(.never)
                .keyboardType(.URL)
            Button("Link") {
                let url = prURL
                prURL = ""
                _Concurrency.Task { _ = await store.linkPullRequest(url) }
            }
            Button("Cancel", role: .cancel) { prURL = "" }
        }
    }

    // MARK: - State

    @ViewBuilder
    private var stateMenu: some View {
        if let task = store.task, !store.states.isEmpty {
            Menu {
                ForEach(store.states) { state in
                    Button {
                        _Concurrency.Task { await store.move(to: state) }
                    } label: {
                        if state.id == task.stateId {
                            SwiftUI.Label(state.name, systemImage: "checkmark")
                        } else {
                            Text(state.name)
                        }
                    }
                }
            } label: {
                HStack(spacing: 4) {
                    StatusIcon(status: task.status, size: 13)
                    Text(task.state.isEmpty ? task.status.title : task.state)
                        .font(.subheadline)
                        .lineLimit(1)
                }
            }
        }
    }

    // MARK: - Timeline

    private var timeline: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 12) {
                    header
                    Divider().overlay(Theme.border)
                    if store.events.isEmpty {
                        Text(store.task?.description.isEmpty == false
                             ? "Nothing happened in this room yet."
                             : "Nothing happened in this room yet. Write what you need to start.")
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                    }
                    ForEach(store.events) { ev in
                        RoomEventRow(
                            event: ev,
                            meId: meId,
                            store: store,
                            onOpenTurn: { openTurn = TurnRef(id: $0) },
                            onOpenFile: { id in
                                if let file = store.files.first(where: { $0.id == id }) { open(file) }
                            }
                        )
                        .id(ev.seq)
                    }
                    Color.clear.frame(height: 1).id("end")
                }
                .padding(16)
            }
            .scrollDismissesKeyboard(.interactively)
            .onChange(of: store.events.count) { _, _ in
                withAnimation { proxy.scrollTo("end", anchor: .bottom) }
            }
            .onChange(of: store.isLoading) { _, loading in
                if !loading { proxy.scrollTo("end", anchor: .bottom) }
            }
        }
    }

    // MARK: - Header

    @ViewBuilder
    private var header: some View {
        if let task = store.task {
            VStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 8) {
                    Text(task.identifier)
                        .font(.caption.monospaced())
                        .foregroundStyle(Theme.textSecondary)
                    if let room = store.room {
                        RoomStatusChip(status: room.status)
                        if room.status == .working, !room.detail.isEmpty {
                            Text(room.detail)
                                .font(.caption2)
                                .foregroundStyle(Theme.textSecondary)
                                .lineLimit(1)
                        }
                    }
                }
                Text(task.title)
                    .font(.title3.weight(.semibold))
                    .foregroundStyle(Theme.textPrimary)

                if let parent = store.parent {
                    NavigationLink(value: RoomRoute(taskId: parent.id)) {
                        Text("Sub-task of ")
                            .foregroundStyle(Theme.textSecondary)
                        + Text(parent.identifier).font(.caption.monospaced())
                            .foregroundStyle(Theme.textPrimary)
                    }
                    .font(.caption)
                }

                if let room = store.room, !room.roles.isEmpty {
                    RoleChips(room: room)
                }

                if !store.subTasks.isEmpty { subTasks }

                files

                if task.projectId != nil { pullRequests(task) }

                if task.projectId != nil, task.status != .done, task.status != .canceled {
                    RoomWakeups(taskId: task.id, refresh: store.events.count)
                }

                if let waiting = store.room?.run?.waiting, !waiting.isEmpty {
                    Notice(text: waiting)
                }

                if let error = store.errorMessage {
                    ErrorBanner(message: error) { store.errorMessage = nil }
                        .padding(.horizontal, -16)
                }
            }
        }
    }

    private var subTasks: some View {
        let done = store.subTasks.filter { $0.status == .done }.count
        return VStack(alignment: .leading, spacing: 6) {
            Button {
                withAnimation { subTasksOpen.toggle() }
            } label: {
                HStack(spacing: 6) {
                    Image(systemName: "chevron.right")
                        .rotationEffect(.degrees(subTasksOpen ? 90 : 0))
                    SectionTitle("Sub-tasks")
                    Text("\(done)/\(store.subTasks.count) done")
                        .font(.caption2.monospaced())
                }
                .font(.caption2)
                .foregroundStyle(Theme.textSecondary)
            }
            if subTasksOpen {
                VStack(spacing: 0) {
                    ForEach(store.subTasks) { sub in
                        NavigationLink(value: RoomRoute(taskId: sub.id)) {
                            HStack(spacing: 8) {
                                Text(sub.identifier)
                                    .font(.caption.monospaced())
                                    .foregroundStyle(Theme.textSecondary)
                                Text(sub.title)
                                    .font(.footnote)
                                    .foregroundStyle(Theme.textPrimary)
                                    .lineLimit(1)
                                Spacer(minLength: 4)
                                Text(sub.state)
                                    .font(.caption2)
                                    .foregroundStyle(Theme.textSecondary)
                                RoomStatusDot(status: sub.roomStatus)
                            }
                            .padding(.horizontal, 10)
                            .padding(.vertical, 8)
                        }
                        if sub.id != store.subTasks.last?.id {
                            Divider().overlay(Theme.border)
                        }
                    }
                }
                .panel()
            }
        }
    }

    @ViewBuilder
    private var files: some View {
        if !store.files.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                SectionTitle("Files")
                AttachmentList(files: store.files, onOpen: open) { file in
                    _Concurrency.Task { await store.deleteFile(file) }
                }
            }
        }
    }

    private func pullRequests(_ task: Task) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                if !task.pullRequests.isEmpty { SectionTitle("Pull requests") }
                Button {
                    linkingPR = true
                } label: {
                    SwiftUI.Label("Link a pull request", systemImage: "link")
                        .font(.caption)
                        .foregroundStyle(Theme.textSecondary)
                }
            }
            if !task.pullRequests.isEmpty {
                VStack(spacing: 0) {
                    ForEach(task.pullRequests) { pr in
                        PullRequestRow(pr: pr)
                            .contextMenu {
                                Button(role: .destructive) {
                                    _Concurrency.Task { await store.unlinkPullRequest(pr) }
                                } label: {
                                    SwiftUI.Label("Unlink", systemImage: "link.badge.minus")
                                }
                            }
                        if pr.id != task.pullRequests.last?.id {
                            Divider().overlay(Theme.border)
                        }
                    }
                }
                .panel()
            }
        }
    }

    // MARK: - Footer

    private var footer: some View {
        VStack(spacing: 10) {
            if store.room != nil, store.task != nil {
                RoomDecisionView(store: store)
            }
            composer
        }
        .padding(.horizontal, 16)
        .padding(.top, 10)
        .padding(.bottom, 8)
        .background(Theme.surface)
        .overlay(alignment: .top) { Divider().overlay(Theme.border) }
    }

    @ViewBuilder
    private var composer: some View {
        if let room = store.room, !room.hasWorkflow {
            Text("This project has no workflow, so no agent works in this room. An owner or admin sets it up in Projects: touch and hold the project, then choose Workflow.")
                .font(.footnote)
                .foregroundStyle(Theme.textSecondary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(12)
                .overlay(
                    RoundedRectangle(cornerRadius: 12)
                        .strokeBorder(Theme.border, style: StrokeStyle(lineWidth: 1, dash: [4]))
                )
        } else {
            VStack(alignment: .leading, spacing: 6) {
                HStack(alignment: .bottom, spacing: 8) {
                    attachMenu
                    TextField(waitsForReply ? "Reply…" : "Write to the room…", text: $draft, axis: .vertical)
                        .lineLimit(1...6)
                        .textFieldStyle(.plain)
                        .foregroundStyle(Theme.textPrimary)
                        .focused($composerFocused)
                        .padding(.vertical, 6)
                    Button {
                        let text = draft
                        _Concurrency.Task {
                            if await store.post(text) { draft = "" }
                        }
                    } label: {
                        Image(systemName: "arrow.up.circle.fill")
                            .font(.system(size: 28))
                            .foregroundStyle(canSend ? Theme.accent : Theme.textSecondary.opacity(0.4))
                    }
                    .disabled(!canSend)
                    .accessibilityLabel("Send")
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 4)
                .panel()

                Text(composerHint)
                    .font(.caption2)
                    .foregroundStyle(Theme.textSecondary)
                    .padding(.leading, 4)
            }
        }
    }

    private var attachMenu: some View {
        AttachmentMenu(disabled: store.isUploading) { files in
            _Concurrency.Task { await store.upload(files) }
        } onError: { message in
            store.errorMessage = message
        } label: {
            Group {
                if store.isUploading {
                    ProgressView().tint(Theme.textSecondary)
                } else {
                    Image(systemName: "paperclip")
                        .font(.system(size: 18))
                        .foregroundStyle(Theme.textSecondary)
                }
            }
            .frame(width: 28, height: 34)
        }
        .accessibilityLabel("Attach files")
    }

    private var waitsForReply: Bool { store.room?.run?.waitKind == "input" }

    private var canSend: Bool {
        !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !store.isPosting
    }

    private var composerHint: String {
        if store.isUploading { return "Uploading…" }
        if store.room?.owner != nil { return "The owner reads your message." }
        if waitsForReply { return "An agent waits for your reply." }
        return "The next agent turn receives your message."
    }

    // MARK: - Files

    /// An image opens full screen with the other images; another file opens
    /// in Quick Look.
    private func open(_ file: Attachment) {
        if file.isImage {
            gallery = ImageGallery(files: store.files, start: file)
        } else {
            _Concurrency.Task { await preview(file) }
        }
    }

    private func preview(_ file: Attachment) async {
        do {
            previewURL = try await AttachmentFiles.localURL(for: file)
        } catch {
            store.errorMessage = "Could not open \(file.name)."
        }
    }
}

// MARK: - Small views

func fileIcon(_ contentType: String) -> String {
    if contentType.hasPrefix("image/") { return "photo" }
    if contentType.hasPrefix("video/") { return "film" }
    if contentType.hasPrefix("text/") || contentType.contains("json") { return "doc.text" }
    if contentType.contains("pdf") { return "doc.richtext" }
    return "doc"
}

struct SectionTitle: View {
    let text: String
    init(_ text: String) { self.text = text }
    var body: some View {
        Text(text.uppercased())
            .font(.caption2.weight(.semibold))
            .tracking(0.6)
            .foregroundStyle(Theme.textSecondary)
    }
}

struct RoomStatusDot: View {
    let status: RoomStatus
    var body: some View {
        Circle()
            .fill(Theme.roomStatus(status))
            .frame(width: 7, height: 7)
            .accessibilityLabel("Room: \(status.title)")
    }
}

/// The status of the bot of a project, as a dot on the corner of the tile
/// of the project. A ring in the color of the background separates it from
/// the tile. Working pulses, unless the person reduces motion.
struct BotStatusDot: View {
    let status: BotStatus
    var size: CGFloat = 10
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var pulse = false

    private var color: Color {
        switch status {
        case .idle: return Theme.roomStatus(.idle)
        case .working: return Theme.roomStatus(.working)
        case .needsInput: return Theme.roomStatus(.needsInput)
        case .error: return Theme.roomStatus(.error)
        }
    }

    var body: some View {
        let animate = status == .working && !reduceMotion
        ZStack {
            if animate {
                Circle()
                    .fill(color.opacity(0.5))
                    .scaleEffect(pulse ? 2.2 : 1)
                    .opacity(pulse ? 0 : 1)
            }
            Circle()
                .fill(color)
                .padding(1.5)
                .background(Circle().fill(Theme.background))
        }
        .frame(width: size, height: size)
        .task(id: animate) {
            guard animate else { return }
            pulse = false
            withAnimation(.easeOut(duration: 1.2).repeatForever(autoreverses: false)) { pulse = true }
        }
        .accessibilityElement()
        .accessibilityLabel("Bot: \(status.title)")
        .accessibilityIdentifier("bot-status-\(status.rawValue)")
    }
}

struct RoomStatusChip: View {
    let status: RoomStatus
    var body: some View {
        HStack(spacing: 5) {
            RoomStatusDot(status: status)
            Text(status.title)
                .font(.caption2.weight(.medium))
                .foregroundStyle(Theme.roomStatus(status))
        }
        .padding(.horizontal, 7)
        .padding(.vertical, 3)
        .background(Theme.roomStatus(status).opacity(0.12))
        .clipShape(Capsule())
    }
}

/// A warm notice, for something a person should know.
struct Notice: View {
    let text: String
    var body: some View {
        Text(text)
            .font(.footnote)
            .foregroundStyle(Theme.textPrimary)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(10)
            .background(Theme.warmAccent.opacity(0.08))
            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Theme.warmAccent.opacity(0.4)))
    }
}

/// The roles of a room, the owner first, each with its agent.
private struct RoleChips: View {
    let room: Room

    var body: some View {
        let roles = room.roles.filter { $0.role == ownerRole } + room.roles.filter { $0.role != ownerRole }
        FlowLayout(spacing: 6) {
            ForEach(roles) { role in
                let working = role.role == ownerRole && (room.owner?.working ?? false)
                HStack(spacing: 5) {
                    Circle().fill(RoleColor.color(role.role)).frame(width: 6, height: 6)
                    Text(role.name).foregroundStyle(Theme.textSecondary)
                    Text(role.agentName.isEmpty ? "no agent" : role.agentName)
                        .foregroundStyle(role.agentName.isEmpty ? Theme.warmAccent : Theme.textSecondary.opacity(0.7))
                    if working {
                        Text("working").foregroundStyle(Theme.accent)
                    }
                }
                .font(.caption2)
                .padding(.horizontal, 8)
                .padding(.vertical, 3)
                .overlay(Capsule().strokeBorder(Theme.border))
            }
        }
    }
}

private struct PullRequestRow: View {
    let pr: PullRequest

    var body: some View {
        let link = URL(string: pr.url)
        HStack(spacing: 8) {
            Image(systemName: icon)
                .foregroundStyle(color)
            Text("#\(pr.number)")
                .font(.caption.monospaced())
                .foregroundStyle(Theme.textPrimary)
            Text(pr.title.isEmpty ? pr.repo : pr.title)
                .font(.footnote)
                .foregroundStyle(Theme.textSecondary)
                .lineLimit(1)
            Spacer(minLength: 4)
            if link != nil {
                Image(systemName: "arrow.up.right")
                    .font(.caption2)
                    .foregroundStyle(Theme.textSecondary)
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .contentShape(Rectangle())
        .onTapGesture {
            if let link { UIApplication.shared.open(link) }
        }
    }

    private var icon: String {
        switch pr.state {
        case .merged: return "arrow.triangle.merge"
        case .closed: return "xmark.circle"
        case .open: return pr.draft ? "circle.dashed" : "arrow.triangle.pull"
        }
    }

    private var color: Color {
        switch pr.state {
        case .merged: return Color(hex: "#8B5CF6")
        case .closed: return Theme.danger
        case .open: return pr.draft ? Theme.textSecondary : Theme.success
        }
    }
}

/// The color of a role in a room, as in the web app.
enum RoleColor {
    private static let known: [String: String] = [
        "dispatcher": "#2f62f0",
        "owner": "#2f62f0",
        "implementer": "#f2704a",
        "reviewer": "#22b573",
        "merger": "#5b8bff",
        "bot": "#14b8a6",
    ]
    private static let palette = ["#f59e1b", "#8b5cf6", "#14b8a6", "#ec4899"]

    static func color(_ role: String) -> Color {
        if let hex = known[role] { return Color(hex: hex) }
        var h: UInt32 = 0
        for scalar in role.unicodeScalars { h = h &* 31 &+ scalar.value }
        return Color(hex: palette[Int(h % UInt32(palette.count))])
    }
}

/// Markdown of an agent or a person, as wide as the space: headings, lists,
/// code, quotes, tables and images, as the web app renders them.
struct MarkdownText: View {
    let content: String
    var style: Font.TextStyle = .subheadline

    var body: some View {
        MarkdownView(content: content, style: style)
            .textSelection(.enabled)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}
