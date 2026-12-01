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
        LazyVGrid(columns: columns, spacing: 8) {
            cell(key: "", label: "No icon", symbol: "circle.slash", tint: Theme.textSecondary)
            ForEach(ProjectIcon.all) { item in
                cell(key: item.key, label: item.label, symbol: item.symbol,
                     tint: Theme.custom(color, fallback: Theme.accent))
            }
        }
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
                .foregroundStyle(Theme.warmAccent)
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
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Theme.warmAccent.opacity(0.4)))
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

    private let palette = ["#3B6FE0", "#D97757", "#5A82D6", "#5E9E6E", "#E5A04B", "#E0C44A", "#B07AD8", "#4AB0B0"]

    private var data: TaskStore { store.data }

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                ScrollView {
                    VStack(alignment: .leading, spacing: 18) {
                        VStack(alignment: .leading, spacing: 8) {
                            FieldLabel("Name")
                            TextField("", text: $name, prompt: Text("Project name").foregroundColor(Theme.textSecondary.opacity(0.6)))
                                .foregroundStyle(Theme.textPrimary)
                                .padding(12).panel()
                        }

                        VStack(alignment: .leading, spacing: 8) {
                            FieldLabel("Description")
                            TextField("", text: $description, prompt: Text("Optional").foregroundColor(Theme.textSecondary.opacity(0.6)), axis: .vertical)
                                .lineLimit(2...5)
                                .foregroundStyle(Theme.textPrimary)
                                .padding(12).panel()
                        }

                        VStack(alignment: .leading, spacing: 8) {
                            FieldLabel("Color")
                            HStack(spacing: 12) {
                                ForEach(palette, id: \.self) { hex in
                                    Circle()
                                        .fill(Color(hex: hex))
                                        .frame(width: 28, height: 28)
                                        .overlay(
                                            Circle().strokeBorder(
                                                Theme.textPrimary,
                                                lineWidth: color.caseInsensitiveCompare(hex) == .orderedSame ? 2 : 0
                                            )
                                        )
                                        .onTapGesture { color = hex }
                                }
                            }
                        }

                        VStack(alignment: .leading, spacing: 8) {
                            FieldLabel("Icon")
                            ProjectIconPicker(icon: $icon, color: color)
                        }

                        if let error = data.errorMessage {
                            ErrorBanner(message: error) { data.errorMessage = nil }
                                .padding(.horizontal, -16)
                        }
                    }
                    .padding(16)
                }
            }
            .navigationTitle("Edit project")
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(Theme.surface, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        submit()
                    } label: {
                        if submitting { ProgressView() } else { Text("Save").bold() }
                    }
                    .disabled(name.trimmingCharacters(in: .whitespaces).isEmpty || submitting)
                }
            }
        }
        .presentationDragIndicator(.visible)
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
