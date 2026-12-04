import SwiftUI

// MARK: - Preferences

/// A preference of the person, shared with the web (Settings > Notifications
/// and Chat). The server keeps them in the preferences of the settings; a
/// missing key has its default.
enum PreferenceKey: String, CaseIterable, Hashable {
    case notifyTaskComplete
    case notifyTaskFailed
    case notifyChatReplies
    /// Only the web uses it: the return key of a phone writes a new line.
    case chatSendOnEnter
    case chatShowTimeline

    var defaultValue: Bool {
        switch self {
        case .notifyChatReplies: return false
        default: return true
        }
    }
}

/// The boolean preferences in the settings of the person.
struct Preferences: Decodable {
    private var values: [String: Bool] = [:]

    init() {}

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: AnyCodingKey.self)
        for key in container.allKeys {
            if let value = try? container.decode(Bool.self, forKey: key) {
                values[key.stringValue] = value
            }
        }
    }

    subscript(key: PreferenceKey) -> Bool {
        get { values[key.rawValue] ?? key.defaultValue }
        set { values[key.rawValue] = newValue }
    }
}

private struct AnyCodingKey: CodingKey {
    let stringValue: String
    let intValue: Int? = nil
    init(stringValue: String) { self.stringValue = stringValue }
    init?(intValue: Int) { return nil }
}

/// A switch of a preference: its name and what it does.
struct PreferenceItem {
    let key: PreferenceKey
    let title: String
    let detail: String
}

/// A page of switches of preferences. Each change is saved at once.
struct PreferencesPage: View {
    let title: String
    let items: [PreferenceItem]
    let footer: String

    @State private var prefs = Preferences()
    @State private var loaded = false
    @State private var errorMessage: String?

    private let api = APIClient.shared

    var body: some View {
        List {
            if let errorMessage {
                ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
            }
            GroupSection {
                ForEach(items, id: \.key) { item in
                    Toggle(isOn: binding(item.key)) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(item.title)
                                .font(.body)
                                .foregroundStyle(Theme.textPrimary)
                            Text(item.detail)
                                .font(.subheadline)
                                .foregroundStyle(Theme.textSecondary)
                        }
                    }
                    .disabled(!loaded)
                }
            } footer: {
                Text(footer)
            }
        }
        .groupedListStyle()
        .navigationTitle(title)
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
    }

    private func binding(_ key: PreferenceKey) -> Binding<Bool> {
        Binding {
            prefs[key]
        } set: { value in
            prefs[key] = value
            _Concurrency.Task {
                do {
                    let settings = try await api.setPreferences([key: value])
                    if let saved = settings.preferences { prefs = saved }
                } catch {
                    prefs[key] = !value
                    errorMessage = message(error)
                }
            }
        }
    }

    private func load() async {
        do {
            prefs = try await api.settings().preferences ?? Preferences()
            loaded = true
        } catch {
            errorMessage = message(error)
        }
    }
}

struct NotificationsSettingsView: View {
    var body: some View {
        PreferencesPage(
            title: "Notifications",
            items: [
                PreferenceItem(key: .notifyTaskComplete, title: "Task completed",
                               detail: "When an agent finishes a task you started."),
                PreferenceItem(key: .notifyTaskFailed, title: "Task failed",
                               detail: "When a task ends in an error."),
                PreferenceItem(key: .notifyChatReplies, title: "Chat replies",
                               detail: "New replies of an agent in a chat you are not looking at."),
            ],
            footer: "The events that cotask tells you about. The same on the web and on this phone."
        )
    }
}

struct ChatSettingsView: View {
    var body: some View {
        PreferencesPage(
            title: "Chat",
            items: [
                PreferenceItem(key: .chatShowTimeline, title: "Show live timeline",
                               detail: "Show the thinking and the tool calls of the agent while it answers."),
            ],
            footer: "When it is off, the chat shows only that the agent is working, then its answer."
        )
    }
}

// MARK: - Appearance

struct AppearanceSettingsView: View {
    @AppStorage(Appearance.storageKey) private var appearance = Appearance.dark

    var body: some View {
        List {
            Section {
                AppearancePicker(selection: $appearance)
                    .listRowBackground(Color.clear)
                    .listRowSeparator(.hidden)
                    .listRowInsets(EdgeInsets(top: 0, leading: GroupedMetrics.inset, bottom: 0, trailing: GroupedMetrics.inset))
            } header: {
                Text("Theme")
                    .padding(.horizontal, GroupedMetrics.padding)
            } footer: {
                Text("System follows the appearance of this device.")
                    .padding(.horizontal, GroupedMetrics.padding)
            }
        }
        .groupedListStyle()
        .navigationTitle("Appearance")
        .navigationBarTitleDisplayMode(.inline)
    }
}

// MARK: - Labels

/// The labels of the team: add one with its colour, or delete one. As
/// Settings > Labels on the web.
struct LabelsSettingsView: View {
    @Environment(AppStore.self) private var app

    /// The colours of the web, in its order.
    static let swatches = [
        "#2f62f0", "#f2704a", "#5b8bff", "#22b573", "#f59e1b",
        "#eab308", "#8b5cf6", "#14b8a6", "#ec4899", "#8a92a3",
    ]

    @State private var labels: [Label] = []
    @State private var name = ""
    @State private var color = Self.swatches[0]
    @State private var busy = false
    @State private var loaded = false
    @State private var errorMessage: String?
    @FocusState private var nameFocused: Bool

    private let api = APIClient.shared
    private var trimmedName: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }

    var body: some View {
        List {
            if let errorMessage {
                ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
            }
            GroupSection {
                HStack(spacing: 12) {
                    Circle()
                        .fill(Color(hex: color))
                        .frame(width: 12, height: 12)
                    TextField("Label name", text: $name)
                        .focused($nameFocused)
                        .submitLabel(.done)
                        .onSubmit(create)
                    if busy {
                        ProgressView()
                    } else {
                        Button("Add", action: create)
                            .fontWeight(.semibold)
                            .buttonStyle(.borderless)
                            .disabled(trimmedName.isEmpty)
                    }
                }
                HStack(spacing: 0) {
                    ForEach(Self.swatches, id: \.self) { swatch in
                        Button {
                            color = swatch
                        } label: {
                            Circle()
                                .fill(Color(hex: swatch))
                                .frame(width: 22, height: 22)
                                .padding(3)
                                .overlay(
                                    Circle().strokeBorder(Theme.textPrimary.opacity(color == swatch ? 0.7 : 0), lineWidth: 2)
                                )
                                .frame(maxWidth: .infinity)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(swatch)
                        .accessibilityAddTraits(color == swatch ? .isSelected : [])
                    }
                }
            } header: {
                Text("New label")
            } footer: {
                Text("Labels group issues across projects. Add them to an issue when you create or edit it.")
            }
            GroupSection {
                if labels.isEmpty && loaded {
                    Text("No labels yet.")
                        .foregroundStyle(Theme.textSecondary)
                }
                ForEach(labels) { label in
                    HStack(spacing: 12) {
                        Circle()
                            .fill(Color(hex: label.color.isEmpty ? "#8a92a3" : label.color))
                            .frame(width: 12, height: 12)
                        Text(label.name)
                            .foregroundStyle(Theme.textPrimary)
                        Spacer()
                    }
                    .contentShape(Rectangle())
                    .swipeActions {
                        Button("Delete", role: .destructive) { delete(label) }
                    }
                    .contextMenu {
                        Button(role: .destructive) {
                            delete(label)
                        } label: {
                            SwiftUI.Label("Delete", systemImage: "trash")
                        }
                    }
                }
            } header: {
                Text(labels.count == 1 ? "1 label" : "\(labels.count) labels")
            } footer: {
                if !labels.isEmpty { Text("Swipe left on a label to delete it.") }
            }
        }
        .groupedListStyle()
        .navigationTitle("Labels")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
    }

    private func load() async {
        do {
            labels = try await api.labels()
            loaded = true
        } catch {
            errorMessage = message(error)
        }
    }

    private func create() {
        guard !trimmedName.isEmpty, !busy else { return }
        busy = true
        errorMessage = nil
        _Concurrency.Task {
            do {
                let label = try await api.createLabel(name: trimmedName, color: color)
                labels.append(label)
                labels.sort { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
                name = ""
                app.data.labels = labels
            } catch {
                errorMessage = message(error)
            }
            busy = false
        }
    }

    private func delete(_ label: Label) {
        labels.removeAll { $0.id == label.id }
        _Concurrency.Task {
            do {
                try await api.deleteLabel(id: label.id)
                app.data.labels = labels
            } catch {
                errorMessage = message(error)
                await load()
            }
        }
    }
}
