import SwiftUI

// MARK: - Avatar

/// The avatar of a person: the picture of the avatar URL when it loads,
/// else the initials of the name.
struct UserAvatar: View {
    let name: String
    let avatarUrl: String?
    var size: CGFloat = 24

    var body: some View {
        if let avatarUrl, let url = URL(string: avatarUrl), !avatarUrl.isEmpty {
            AsyncImage(url: url) { phase in
                if let image = phase.image {
                    image.resizable().scaledToFill()
                } else {
                    initialsView
                }
            }
            .frame(width: size, height: size)
            .clipShape(Circle())
        } else {
            initialsView
        }
    }

    private var initialsView: some View {
        ZStack {
            Circle().fill(Theme.accent.opacity(0.2))
            Text(Self.initials(of: name))
                .font(.system(size: size * 0.38, weight: .bold))
                .foregroundStyle(Theme.accent)
        }
        .frame(width: size, height: size)
    }

    static func initials(of source: String) -> String {
        let parts = source.split(separator: " ")
        if parts.count >= 2 {
            return String(parts[0].prefix(1) + parts[1].prefix(1)).uppercased()
        }
        return String(source.prefix(2)).uppercased()
    }
}

// MARK: - Status icon

/// Status glyph in the status color.
struct StatusIcon: View {
    let status: TaskStatus
    var size: CGFloat = 16

    var body: some View {
        Image(systemName: status.symbolName)
            .font(.system(size: size, weight: .medium))
            .foregroundStyle(Theme.status(status))
    }
}

// MARK: - Menu icons

/// A view drawn as a picture, for the icon of a menu item. A menu draws an
/// SF Symbol in one colour and cannot show a view, but keeps the colours of a
/// picture: so the coloured status icons, the priority bars and the avatars
/// of the chips show in their menus too.
@MainActor
enum MenuIcon {
    static func image(_ content: some View, scheme: ColorScheme, scale: CGFloat) -> Image {
        let renderer = ImageRenderer(content: content.environment(\.colorScheme, scheme))
        renderer.scale = scale
        guard let ui = renderer.uiImage else { return Image(systemName: "circle") }
        return Image(uiImage: ui.withRenderingMode(.alwaysOriginal))
    }
}

/// The items of a menu that picks a status, each with its coloured icon.
struct StatusMenuItems: View {
    @Binding var selection: TaskStatus
    @Environment(\.colorScheme) private var scheme
    @Environment(\.displayScale) private var scale

    var body: some View {
        Picker("Status", selection: $selection) {
            ForEach(TaskStatus.allCases) { s in
                SwiftUI.Label { Text(s.title) } icon: {
                    MenuIcon.image(StatusIcon(status: s, size: 17), scheme: scheme, scale: scale)
                }
                .tag(s)
            }
        }
        .pickerStyle(.inline)
    }
}

/// The items of a menu that picks a state of a project, by id.
struct StateMenuItems: View {
    let states: [ProjectState]
    @Binding var selection: String
    @Environment(\.colorScheme) private var scheme
    @Environment(\.displayScale) private var scale

    var body: some View {
        Picker("State", selection: $selection) {
            ForEach(states) { state in
                SwiftUI.Label { Text(state.name) } icon: {
                    MenuIcon.image(StatusIcon(status: state.category, size: 17), scheme: scheme, scale: scale)
                }
                .tag(state.id)
            }
        }
        .pickerStyle(.inline)
    }
}

/// The items of a menu that picks a priority, each with its bars.
struct PriorityMenuItems: View {
    @Binding var selection: Priority
    @Environment(\.colorScheme) private var scheme
    @Environment(\.displayScale) private var scale

    var body: some View {
        Picker("Priority", selection: $selection) {
            ForEach(Priority.allCases.reversed()) { p in
                SwiftUI.Label { Text(p.title) } icon: {
                    MenuIcon.image(PriorityIndicator(priority: p), scheme: scheme, scale: scale)
                }
                .tag(p)
            }
        }
        .pickerStyle(.inline)
    }
}

/// The items of a menu that picks an assignee, each member with an avatar.
/// The empty id stands for no assignee.
struct AssigneeMenuItems: View {
    let users: [User]
    @Binding var selection: String
    @Environment(\.colorScheme) private var scheme
    @Environment(\.displayScale) private var scale

    var body: some View {
        Picker("Assignee", selection: $selection) {
            SwiftUI.Label { Text("No assignee") } icon: {
                MenuIcon.image(
                    Image(systemName: "person.crop.circle.dashed")
                        .font(.system(size: 19))
                        .foregroundStyle(Theme.textSecondary),
                    scheme: scheme, scale: scale
                )
            }
            .tag("")
            ForEach(users) { user in
                let name = user.name.isEmpty ? user.email : user.name
                SwiftUI.Label { Text(name) } icon: {
                    MenuIcon.image(UserAvatar(name: name, avatarUrl: nil, size: 22), scheme: scheme, scale: scale)
                }
                .tag(user.id)
            }
        }
        .pickerStyle(.inline)
    }
}

/// The items of a filter menu on a status: "Any status", then each status
/// with its coloured icon, as in the menus of an issue.
struct StatusFilterMenuItems: View {
    @Binding var selection: TaskStatus?
    @Environment(\.colorScheme) private var scheme
    @Environment(\.displayScale) private var scale

    var body: some View {
        Picker("Status", selection: $selection) {
            SwiftUI.Label("Any status", systemImage: "line.3.horizontal.decrease.circle").tag(TaskStatus?.none)
            ForEach(TaskStatus.allCases) { s in
                SwiftUI.Label { Text(s.title) } icon: {
                    MenuIcon.image(StatusIcon(status: s, size: 17), scheme: scheme, scale: scale)
                }
                .tag(TaskStatus?.some(s))
            }
        }
        .pickerStyle(.inline)
    }
}

/// The items of a filter menu on a priority: "Any priority", then each
/// priority with its bars.
struct PriorityFilterMenuItems: View {
    @Binding var selection: Priority?
    @Environment(\.colorScheme) private var scheme
    @Environment(\.displayScale) private var scale

    var body: some View {
        Picker("Priority", selection: $selection) {
            SwiftUI.Label("Any priority", systemImage: "line.3.horizontal.decrease").tag(Priority?.none)
            ForEach(Priority.allCases.reversed()) { p in
                SwiftUI.Label { Text(p.title) } icon: {
                    MenuIcon.image(PriorityIndicator(priority: p), scheme: scheme, scale: scale)
                }
                .tag(Priority?.some(p))
            }
        }
        .pickerStyle(.inline)
    }
}

// MARK: - Priority indicator

/// Compact bar-style priority indicator (Linear-style ascending bars).
struct PriorityIndicator: View {
    let priority: Priority

    var body: some View {
        switch priority {
        case .none:
            Image(systemName: "minus")
                .font(.system(size: 11, weight: .bold))
                .foregroundStyle(Theme.priority(.none))
                .frame(width: 14, height: 14)
        case .urgent:
            Image(systemName: "exclamationmark.square.fill")
                .font(.system(size: 13))
                .foregroundStyle(Theme.priority(.urgent))
                .frame(width: 14, height: 14)
        default:
            bars
        }
    }

    private var bars: some View {
        HStack(alignment: .bottom, spacing: 1.5) {
            ForEach(0..<3, id: \.self) { i in
                RoundedRectangle(cornerRadius: 1)
                    .fill(i < filledBars ? Theme.priority(priority) : Theme.priority(priority).opacity(0.25))
                    .frame(width: 3, height: barHeight(i))
            }
        }
        .frame(width: 14, height: 14, alignment: .bottom)
    }

    private var filledBars: Int {
        switch priority {
        case .low: return 1
        case .medium: return 2
        case .high: return 3
        default: return 0
        }
    }

    private func barHeight(_ index: Int) -> CGFloat {
        switch index {
        case 0: return 5
        case 1: return 9
        default: return 13
        }
    }
}

// MARK: - Label chip

struct LabelChip: View {
    let label: Label

    var body: some View {
        HStack(spacing: 4) {
            Circle()
                .fill(Theme.custom(label.color))
                .frame(width: 6, height: 6)
            Text(label.name)
                .font(.caption2)
                .foregroundStyle(Theme.textSecondary)
        }
        .padding(.horizontal, 6)
        .padding(.vertical, 2)
        .background(Theme.surface)
        .clipShape(Capsule())
        .overlay(Capsule().strokeBorder(Theme.border))
    }
}

// MARK: - Project dot

/// The mark of a project: its icon in its color, or a dot of its color when
/// it has no icon.
struct ProjectDot: View {
    let color: String
    var icon: String = ""
    var size: CGFloat = 10

    var body: some View {
        if let symbol = ProjectIcon.symbol(for: icon) {
            Image(systemName: symbol)
                .font(.system(size: size * 1.35, weight: .semibold))
                .foregroundStyle(Theme.custom(color, fallback: Theme.accent))
                .frame(width: size * 1.7, height: size * 1.7)
        } else {
            Circle()
                .fill(Theme.custom(color, fallback: Theme.accent))
                .frame(width: size, height: size)
        }
    }
}

/// The mark of a project on a rounded square of a light tint of its color,
/// as in the list of the projects.
struct ProjectTile: View {
    let color: String
    var icon: String = ""
    /// The side of the square.
    var size: CGFloat = 36

    var body: some View {
        let tint = Theme.custom(color, fallback: Theme.accent)
        ZStack {
            RoundedRectangle(cornerRadius: size * 0.28, style: .continuous)
                .fill(tint.opacity(0.15))
            if let symbol = ProjectIcon.symbol(for: icon) {
                Image(systemName: symbol)
                    .font(.system(size: size * 0.44, weight: .semibold))
                    .foregroundStyle(tint)
            } else {
                Circle()
                    .fill(tint)
                    .frame(width: size * 0.36, height: size * 0.36)
            }
        }
        .frame(width: size, height: size)
    }
}

/// A built-in icon of a project. The keys are the ones of the server and of
/// the web app (PROJECT_ICONS in packages/core), which draws them with Lucide.
struct ProjectIcon: Identifiable, Hashable {
    let key: String
    let label: String
    let symbol: String
    var id: String { key }

    static let all: [ProjectIcon] = [
        .init(key: "code", label: "Code", symbol: "chevron.left.forwardslash.chevron.right"),
        .init(key: "web", label: "Web", symbol: "globe"),
        .init(key: "mobile", label: "Mobile", symbol: "iphone"),
        .init(key: "server", label: "Server", symbol: "server.rack"),
        .init(key: "cloud", label: "Cloud", symbol: "cloud"),
        .init(key: "data", label: "Data", symbol: "chart.bar"),
        .init(key: "ai", label: "AI", symbol: "sparkles"),
        .init(key: "design", label: "Design", symbol: "paintpalette"),
        .init(key: "docs", label: "Docs", symbol: "doc.text"),
        .init(key: "book", label: "Knowledge", symbol: "book"),
        .init(key: "research", label: "Research", symbol: "testtube.2"),
        .init(key: "bug", label: "Bugs", symbol: "ladybug"),
        .init(key: "security", label: "Security", symbol: "checkmark.shield"),
        .init(key: "product", label: "Product", symbol: "shippingbox"),
        .init(key: "marketing", label: "Marketing", symbol: "megaphone"),
        .init(key: "sales", label: "Sales", symbol: "briefcase"),
        .init(key: "finance", label: "Finance", symbol: "creditcard"),
        .init(key: "support", label: "Support", symbol: "headphones"),
        .init(key: "team", label: "Team", symbol: "person.2"),
        .init(key: "calendar", label: "Events", symbol: "calendar"),
        .init(key: "goal", label: "Goals", symbol: "target"),
        .init(key: "game", label: "Game", symbol: "gamecontroller"),
        .init(key: "home", label: "Personal", symbol: "house"),
        .init(key: "star", label: "Favorite", symbol: "star"),
        .init(key: "folder", label: "Folder", symbol: "folder"),
        .init(key: "file", label: "File", symbol: "doc"),
        .init(key: "note", label: "Note", symbol: "note.text"),
        .init(key: "database", label: "Database", symbol: "cylinder.split.1x2"),
        .init(key: "terminal", label: "Terminal", symbol: "apple.terminal"),
        .init(key: "braces", label: "Braces", symbol: "curlybraces"),
        .init(key: "git", label: "Branch", symbol: "arrow.triangle.branch"),
        .init(key: "cpu", label: "Chip", symbol: "cpu"),
        .init(key: "browser", label: "Browser", symbol: "macwindow"),
        .init(key: "monitor", label: "Desktop", symbol: "desktopcomputer"),
        .init(key: "keyboard", label: "Keyboard", symbol: "keyboard"),
        .init(key: "printer", label: "Printer", symbol: "printer"),
        .init(key: "wifi", label: "Network", symbol: "wifi"),
        .init(key: "link", label: "Link", symbol: "link"),
        .init(key: "apps", label: "Apps", symbol: "square.grid.2x2"),
        .init(key: "table", label: "Table", symbol: "tablecells"),
        .init(key: "org", label: "Organization", symbol: "rectangle.connected.to.line.below"),
        .init(key: "trend", label: "Growth", symbol: "chart.line.uptrend.xyaxis"),
        .init(key: "lab", label: "Lab", symbol: "flask"),
        .init(key: "atom", label: "Science", symbol: "atom"),
        .init(key: "idea", label: "Ideas", symbol: "lightbulb"),
        .init(key: "tools", label: "Tools", symbol: "wrench.adjustable"),
        .init(key: "hammer", label: "Build", symbol: "hammer"),
        .init(key: "ruler", label: "Ruler", symbol: "ruler"),
        .init(key: "layers", label: "Layers", symbol: "square.3.layers.3d"),
        .init(key: "shapes", label: "Shapes", symbol: "square.on.circle"),
        .init(key: "puzzle", label: "Puzzle", symbol: "puzzlepiece"),
        .init(key: "brush", label: "Brush", symbol: "paintbrush"),
        .init(key: "pen", label: "Writing", symbol: "pencil"),
        .init(key: "eraser", label: "Eraser", symbol: "eraser"),
        .init(key: "text", label: "Text", symbol: "textformat"),
        .init(key: "image", label: "Image", symbol: "photo"),
        .init(key: "camera", label: "Camera", symbol: "camera"),
        .init(key: "video", label: "Video", symbol: "video"),
        .init(key: "film", label: "Film", symbol: "film"),
        .init(key: "music", label: "Music", symbol: "music.note"),
        .init(key: "mic", label: "Podcast", symbol: "mic"),
        .init(key: "volume", label: "Audio", symbol: "speaker.wave.2"),
        .init(key: "education", label: "Education", symbol: "graduationcap"),
        .init(key: "library", label: "Library", symbol: "books.vertical"),
        .init(key: "newspaper", label: "News", symbol: "newspaper"),
        .init(key: "bookmark", label: "Bookmark", symbol: "bookmark"),
        .init(key: "tag", label: "Tag", symbol: "tag"),
        .init(key: "checklist", label: "Checklist", symbol: "checklist"),
        .init(key: "clipboard", label: "Clipboard", symbol: "clipboard"),
        .init(key: "inbox", label: "Inbox", symbol: "tray"),
        .init(key: "archive", label: "Archive", symbol: "archivebox"),
        .init(key: "mail", label: "Mail", symbol: "envelope"),
        .init(key: "chat", label: "Chat", symbol: "bubble.left"),
        .init(key: "phone", label: "Phone", symbol: "phone"),
        .init(key: "send", label: "Send", symbol: "paperplane"),
        .init(key: "bell", label: "Notifications", symbol: "bell"),
        .init(key: "contact", label: "Contacts", symbol: "person.text.rectangle"),
        .init(key: "smile", label: "Fun", symbol: "face.smiling"),
        .init(key: "like", label: "Feedback", symbol: "hand.thumbsup"),
        .init(key: "heart", label: "Heart", symbol: "heart"),
        .init(key: "health", label: "Health", symbol: "waveform.path.ecg"),
        .init(key: "pill", label: "Medicine", symbol: "pills"),
        .init(key: "fitness", label: "Fitness", symbol: "dumbbell"),
        .init(key: "bike", label: "Cycling", symbol: "bicycle"),
        .init(key: "eye", label: "Review", symbol: "eye"),
        .init(key: "explore", label: "Explore", symbol: "binoculars"),
        .init(key: "scan", label: "Scan", symbol: "viewfinder"),
        .init(key: "lock", label: "Lock", symbol: "lock"),
        .init(key: "key", label: "Key", symbol: "key"),
        .init(key: "legal", label: "Legal", symbol: "scalemass"),
        .init(key: "bank", label: "Bank", symbol: "building.columns"),
        .init(key: "building", label: "Company", symbol: "building.2"),
        .init(key: "store", label: "Store", symbol: "storefront"),
        .init(key: "cart", label: "Shopping", symbol: "cart"),
        .init(key: "dollar", label: "Revenue", symbol: "dollarsign"),
        .init(key: "percent", label: "Percent", symbol: "percent"),
        .init(key: "hash", label: "Channel", symbol: "number"),
        .init(key: "ticket", label: "Tickets", symbol: "ticket"),
        .init(key: "gift", label: "Gift", symbol: "gift"),
        .init(key: "trophy", label: "Trophy", symbol: "trophy"),
        .init(key: "crown", label: "Crown", symbol: "crown"),
        .init(key: "gem", label: "Gem", symbol: "diamond"),
        .init(key: "flag", label: "Flag", symbol: "flag"),
        .init(key: "pin", label: "Pin", symbol: "pin"),
        .init(key: "location", label: "Location", symbol: "mappin"),
        .init(key: "map", label: "Map", symbol: "map"),
        .init(key: "signpost", label: "Roadmap", symbol: "signpost.right"),
        .init(key: "plane", label: "Travel", symbol: "airplane"),
        .init(key: "car", label: "Car", symbol: "car"),
        .init(key: "truck", label: "Delivery", symbol: "truck.box"),
        .init(key: "clock", label: "Clock", symbol: "clock"),
        .init(key: "timer", label: "Timer", symbol: "timer"),
        .init(key: "alarm", label: "Alarm", symbol: "alarm"),
        .init(key: "bolt", label: "Fast", symbol: "bolt"),
        .init(key: "flame", label: "Hot", symbol: "flame"),
        .init(key: "sun", label: "Sun", symbol: "sun.max"),
        .init(key: "sunrise", label: "Morning", symbol: "sunrise"),
        .init(key: "moon", label: "Moon", symbol: "moon"),
        .init(key: "night", label: "Night", symbol: "moon.stars"),
        .init(key: "umbrella", label: "Umbrella", symbol: "umbrella"),
        .init(key: "temperature", label: "Temperature", symbol: "thermometer.medium"),
        .init(key: "leaf", label: "Nature", symbol: "leaf"),
        .init(key: "tree", label: "Tree", symbol: "tree"),
        .init(key: "mountain", label: "Outdoors", symbol: "mountain.2"),
        .init(key: "bird", label: "Bird", symbol: "bird"),
        .init(key: "paw", label: "Pets", symbol: "pawprint"),
        .init(key: "coffee", label: "Coffee", symbol: "cup.and.saucer"),
        .init(key: "hand", label: "Hand", symbol: "hand.raised"),
        .init(key: "tap", label: "Interaction", symbol: "hand.tap"),
        .init(key: "accessibility", label: "Accessibility", symbol: "figure.arms.open"),
    ]

    static func symbol(for key: String) -> String? {
        guard !key.isEmpty else { return nil }
        return all.first { $0.key == key }?.symbol
    }
}

/// A grid of the built-in icons, drawn in the color of the project.
struct ProjectIconPicker: View {
    @Binding var icon: String
    let color: String

    private let columns = Array(repeating: GridItem(.flexible(), spacing: 8), count: 6)

    var body: some View {
        ScrollView {
            LazyVGrid(columns: columns, spacing: 8) {
                cell(key: "", label: "No icon", symbol: "circle.slash", tint: Theme.textSecondary)
                ForEach(ProjectIcon.all) { item in
                    cell(key: item.key, label: item.label, symbol: item.symbol,
                         tint: Theme.custom(color, fallback: Theme.accent))
                }
            }
            .padding(2)
        }
        .frame(maxHeight: 260)
        .scrollIndicators(.automatic)
    }

    private func cell(key: String, label: String, symbol: String, tint: Color) -> some View {
        let selected = icon == key
        return Button {
            icon = key
        } label: {
            Image(systemName: symbol)
                .font(.system(size: 18, weight: .medium))
                .foregroundStyle(tint)
                .frame(maxWidth: .infinity)
                .frame(height: 44)
                .background(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .fill(selected ? Theme.panel : Color.clear)
                )
                .overlay(
                    RoundedRectangle(cornerRadius: 10, style: .continuous)
                        .strokeBorder(selected ? Theme.accent : Theme.border, lineWidth: selected ? 2 : 1)
                )
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(label)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

// MARK: - Empty / error states

struct EmptyStateView: View {
    let icon: String
    let title: String
    let message: String

    var body: some View {
        VStack(spacing: 12) {
            Image(systemName: icon)
                .font(.system(size: 36))
                .foregroundStyle(Theme.textSecondary)
            Text(title)
                .font(.headline)
                .foregroundStyle(Theme.textPrimary)
            Text(message)
                .font(.subheadline)
                .foregroundStyle(Theme.textSecondary)
                .multilineTextAlignment(.center)
        }
        .padding(32)
        .frame(maxWidth: .infinity)
    }
}

// MARK: - Inline error banner

struct ErrorBanner: View {
    let message: String
    var onDismiss: (() -> Void)?

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(Theme.danger)
            Text(message)
                .font(.footnote)
                .foregroundStyle(Theme.textPrimary)
            Spacer()
            if let onDismiss {
                Button {
                    onDismiss()
                } label: {
                    Image(systemName: "xmark")
                        .font(.caption)
                        .foregroundStyle(Theme.textSecondary)
                }
            }
        }
        .padding(10)
        .background(Theme.panel)
        .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Theme.danger.opacity(0.4)))
        .padding(.horizontal)
    }
}

/// Sheet to edit the name, description, color and icon of a project.
struct EditProjectView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    let project: Project

    @State private var name = ""
    @State private var description = ""
    @State private var color = ""
    @State private var icon = ""
    @State private var submitting = false

    private var data: TaskStore { store.data }

    var body: some View {
        ComposerSheet(
            submitIcon: "checkmark",
            submitLabel: "Save",
            canSubmit: !name.trimmingCharacters(in: .whitespaces).isEmpty && !submitting,
            submitting: submitting,
            onClose: { dismiss() },
            onSubmit: submit
        ) {
            ComposerCapsule(text: project.key) {
                ProjectDot(color: color, icon: icon, size: 12)
            }
        } content: {
            ComposerTitleField(prompt: "Project name", text: $name)
            ComposerBodyField(prompt: "Add a short summary…", text: $description)
            if let error = data.errorMessage {
                ErrorBanner(message: error) { data.errorMessage = nil }
                    .padding(.horizontal, -16)
            }
        } bar: {
            PillBar {
                ProjectLookPill(color: $color, icon: $icon)
            }
        }
        .onAppear {
            name = project.name
            description = project.description
            color = project.color
            icon = project.icon
        }
    }

    private func submit() {
        submitting = true
        let fields: [String: AnyEncodable] = [
            "name": AnyEncodable(name.trimmingCharacters(in: .whitespacesAndNewlines)),
            "description": AnyEncodable(description),
            "color": AnyEncodable(color),
            "icon": AnyEncodable(icon),
        ]
        _Concurrency.Task {
            let ok = await data.updateProject(project, fields: fields)
            submitting = false
            if ok { dismiss() }
        }
    }
}

// MARK: - Agent icon

/// The brand mark of an agent's provider (from LobeHub Icons,
/// https://lobehub.com/icons, MIT) in a rounded tile; a provider with no mark
/// keeps the generic `cpu` symbol in accent blue.
struct AgentIconTile: View {
    let provider: String?
    var size: CGFloat = 28
    /// A circle, as an avatar in the activity of an issue, instead of a tile.
    var circle = false

    /// Whether the provider has a brand mark.
    static func hasMark(_ provider: String?) -> Bool {
        AgentIconTile(provider: provider).mark != nil
    }

    /// The asset of the brand mark, and whether it is a one-colour template.
    private var mark: (name: String, template: Bool)? {
        switch (provider ?? "").trimmingCharacters(in: .whitespaces).lowercased() {
        case "claude", "claude-code", "claudecode": return ("AgentClaude", false)
        case "codex": return ("AgentCodex", false)
        case "cursor", "cursor-agent": return ("AgentCursor", true)
        case "opencode": return ("AgentOpenCode", true)
        case "gemini", "gemini-cli", "geminicli": return ("AgentGemini", false)
        case "copilot", "github-copilot", "githubcopilot", "copilot-cli": return ("AgentCopilot", true)
        case "grok", "grok-build", "grok-cli": return ("AgentGrok", true)
        case "pi", "pi-coding-agent": return ("AgentPi", true)
        default: return nil
        }
    }

    var body: some View {
        Group {
            if let mark {
                Image(mark.name)
                    .resizable()
                    .renderingMode(mark.template ? .template : .original)
                    .scaledToFit()
                    .foregroundStyle(Theme.textPrimary)
                    .frame(width: size * 0.57, height: size * 0.57)
            } else {
                Image(systemName: "cpu")
                    .foregroundStyle(Theme.accent)
            }
        }
        .frame(width: size, height: size)
        .background(mark == nil ? Theme.accent.opacity(0.12) : Theme.textPrimary.opacity(0.06))
        .clipShape(RoundedRectangle(cornerRadius: circle ? size / 2 : size / 4, style: .continuous))
        .accessibilityHidden(true)
    }
}
