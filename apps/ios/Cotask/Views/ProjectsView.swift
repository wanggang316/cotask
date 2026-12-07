import SwiftUI

/// Projects list. Selecting a project opens the channel of its bot, whose
/// header has a button to the page of the project (issues, schedules and
/// settings). Also supports creating
/// and deleting projects.
struct ProjectsView: View {
    @Environment(AppStore.self) private var store
    var onSelectProject: () -> Void

    @State private var showCreate = false
    /// The project whose workflow is open.
    @State private var workflowProject: Project?
    /// The project whose channel is open.
    @State private var channelProject: Project?
    /// The project whose page (issues, schedules, settings) is open.
    @State private var detailProject: Project?
    /// The project whose name, color and icon are being edited.
    @State private var editingProject: Project?

    private var data: TaskStore { store.data }

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                content
            }
            .navigationTitle("Projects")
            .navigationBarTitleDisplayMode(.large)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button { showCreate = true } label: { Image(systemName: "plus") }
                }
            }
            .sheet(isPresented: $showCreate) {
                CreateProjectView()
            }
            .sheet(item: $editingProject) { project in
                EditProjectView(project: project)
            }
            .navigationDestination(item: $workflowProject) { project in
                WorkflowView(projectId: project.id).hidesTabBar()
            }
            .navigationDestination(item: $detailProject) { project in
                ProjectDetailView(project: project).hidesTabBar()
            }
            .navigationDestination(item: $channelProject) { project in
                ChannelView(project: project, opensProject: true)
                    .hidesTabBar()
            }
            .task { await data.listenProjects() }
        }
    }

    @ViewBuilder
    private var content: some View {
        if data.projects.isEmpty && !data.isLoading {
            ScrollView {
                EmptyStateView(
                    icon: "folder.badge.plus",
                    title: "No projects",
                    message: "Create a project to group your issues."
                )
                .padding(.top, 60)
            }
            .refreshable { await data.reloadProjects() }
        } else {
            List {
                Section {
                    ForEach(data.projects.filter { !$0.isArchived }) { project in
                        projectRow(project)
                    }
                }
                let archived = data.projects.filter { $0.isArchived }
                if !archived.isEmpty {
                    Section("Archived") {
                        ForEach(archived) { projectRow($0) }
                    }
                }
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            .background(Theme.background)
            .refreshable { await data.reloadProjects() }
        }
    }

    /// Filters the Issues tab to a project and shows it.
    private func openIssues(of project: Project) {
        data.query.projectId = project.id
        data.query.noProject = false
        _Concurrency.Task { await data.refreshTasks() }
        onSelectProject()
    }

    private func projectRow(_ project: Project) -> some View {
        Button {
            channelProject = project
        } label: {
            HStack(spacing: 14) {
                ProjectTile(color: project.color, icon: project.icon, size: 36)
                    .overlay(alignment: .bottomTrailing) {
                        if let bot = project.bot {
                            BotStatusDot(status: bot).offset(x: 3, y: 3)
                        }
                    }
                VStack(alignment: .leading, spacing: 3) {
                    Text(project.name)
                        .font(.body)
                        .foregroundStyle(Theme.textPrimary)
                        .lineLimit(1)
                    Text([project.key, project.lastActivityDisplay].filter { !$0.isEmpty }.joined(separator: " · "))
                        .font(.subheadline)
                        .foregroundStyle(Theme.textSecondary)
                        .lineLimit(1)
                }
                Spacer(minLength: 0)
            }
            .padding(.vertical, 6)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityHint("Opens the bot of the project")
        .listRowBackground(Theme.background)
        .listRowSeparator(.hidden)
        .contextMenu {
            Button {
                detailProject = project
            } label: {
                SwiftUI.Label("Open project", systemImage: "square.stack")
            }
            Button {
                editingProject = project
            } label: {
                SwiftUI.Label("Edit", systemImage: "pencil")
            }
            Button {
                openIssues(of: project)
            } label: {
                SwiftUI.Label("Issues", systemImage: "checklist")
            }
            Button {
                workflowProject = project
            } label: {
                SwiftUI.Label("Workflow", systemImage: "point.3.connected.trianglepath.dotted")
            }
        }
        .swipeActions(edge: .leading) {
            Button {
                workflowProject = project
            } label: {
                SwiftUI.Label("Workflow", systemImage: "point.3.connected.trianglepath.dotted")
            }
            .tint(Theme.accent)
            Button {
                openIssues(of: project)
            } label: {
                SwiftUI.Label("Issues", systemImage: "checklist")
            }
            .tint(Theme.warmAccent)
        }
        .swipeActions(edge: .trailing) {
            Button(role: .destructive) {
                _Concurrency.Task { await data.deleteProject(project) }
            } label: {
                SwiftUI.Label("Delete", systemImage: "trash")
            }
            Button {
                editingProject = project
            } label: {
                SwiftUI.Label("Edit", systemImage: "pencil")
            }
            .tint(Theme.textSecondary)
        }
    }
}

/// Sheet to create a new project, laid out like the new issue sheet: a large
/// name and summary, and the key and color as pills above the keyboard.
struct CreateProjectView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var name = ""
    @State private var key = ""
    @State private var description = ""
    @State private var color = "#2F62F0"
    @State private var icon = ""
    @State private var repoUrl = ""
    @State private var submitting = false
    @FocusState private var focus: Field?

    private enum Field { case name, description }

    static let palette = ["#2F62F0", "#F2704A", "#5B8BFF", "#22B573", "#F59E1B", "#EAB308", "#8B5CF6", "#14B8A6"]

    private var data: TaskStore { store.data }

    private var canSubmit: Bool {
        !name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !submitting
    }

    /// The key the server derives from the name when none is typed: its
    /// first three letters or digits, else PRJ.
    private var suggestedKey: String {
        let key = String(name.filter { $0.isASCII && ($0.isLetter || $0.isNumber) }.prefix(3)).uppercased()
        return key.isEmpty ? "PRJ" : key
    }

    var body: some View {
        ComposerSheet(
            submitLabel: "Create project",
            canSubmit: canSubmit,
            submitting: submitting,
            onClose: { dismiss() },
            onSubmit: submit
        ) {
            ComposerCapsule(text: key.isEmpty ? (name.isEmpty ? "New project" : suggestedKey) : key,
                            active: !name.isEmpty || !key.isEmpty) {
                ProjectDot(color: color, icon: icon, size: 12)
            }
        } content: {
            ComposerTitleField(prompt: "Project name", text: $name) { focus = .description }
                .focused($focus, equals: .name)
            ComposerBodyField(prompt: "Add a short summary…", text: $description)
                .focused($focus, equals: .description)
            if let error = data.errorMessage {
                ErrorBanner(message: error) { data.errorMessage = nil }
                    .padding(.horizontal, -16)
            }
        } bar: {
            PillBar {
                ProjectLookPill(color: $color, icon: $icon)
                TextPill(
                    title: "Key",
                    systemImage: "number",
                    placeholder: suggestedKey,
                    text: $key,
                    message: "1–6 letters or digits. Issues are named \(key.isEmpty ? suggestedKey : key)-1, -2, and so on. Leave it empty to use \(suggestedKey).",
                    autocapitalization: .characters,
                    transform: { String($0.uppercased().filter { $0.isLetter || $0.isNumber }.prefix(6)) }
                )
                TextPill(
                    title: "GitHub repo",
                    systemImage: "chevron.left.forwardslash.chevron.right",
                    placeholder: "owner/name or a git URL",
                    text: $repoUrl,
                    message: "Optional. The repository the agents of this project work in."
                )
            }
        }
        .task {
            // The keyboard opens once the sheet is up.
            try? await _Concurrency.Task.sleep(for: .milliseconds(400))
            if focus == nil { focus = .name }
        }
    }

    private func submit() {
        guard canSubmit else { return }
        submitting = true
        let req = ProjectCreateRequest(
            key: key,
            name: name.trimmingCharacters(in: .whitespacesAndNewlines),
            description: description.trimmingCharacters(in: .whitespacesAndNewlines),
            color: color,
            icon: icon,
            repoUrl: repoUrl
        )
        _Concurrency.Task {
            let ok = await data.createProject(req)
            submitting = false
            if ok { dismiss() }
        }
    }
}

/// A grid of the colors of a project, for a popover.
struct ColorSwatches: View {
    @Binding var selection: String
    var palette = CreateProjectView.palette
    var columns = 4
    var size: CGFloat = 32
    var onPick: () -> Void = {}

    var body: some View {
        LazyVGrid(columns: Array(repeating: GridItem(.fixed(size), spacing: 10), count: columns), spacing: 10) {
            ForEach(palette, id: \.self) { hex in
                Button {
                    selection = hex
                    onPick()
                } label: {
                    Circle()
                        .fill(Color(hex: hex))
                        .frame(width: size, height: size)
                        .overlay {
                            if selection.caseInsensitiveCompare(hex) == .orderedSame {
                                Image(systemName: "checkmark")
                                    .font(.system(size: 13, weight: .bold))
                                    .foregroundStyle(.white)
                            }
                        }
                }
                .accessibilityLabel(hex)
            }
        }
        .padding(16)
    }
}

/// The look of a project as a pill: a tap opens its color and its icon.
struct ProjectLookPill: View {
    @Binding var color: String
    @Binding var icon: String
    @State private var open = false

    var body: some View {
        Button {
            open = true
        } label: {
            PropertyPill(text: icon.isEmpty ? "Icon" : (ProjectIcon.all.first { $0.key == icon }?.label ?? "Icon"),
                         active: !icon.isEmpty) {
                ProjectDot(color: color, icon: icon, size: 11)
            }
        }
        .popover(isPresented: $open) {
            VStack(alignment: .leading, spacing: 4) {
                ColorSwatches(selection: $color, columns: 8, size: 26)
                Rectangle().fill(Theme.border).frame(height: 1).padding(.horizontal, 16)
                ProjectIconPicker(icon: $icon, color: color)
                    .padding(16)
            }
            .frame(width: 320)
            .presentationCompactAdaptation(.popover)
        }
    }
}
