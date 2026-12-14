import SwiftUI

/// Tap a project to open its channel. Long-press it for project actions.
struct ProjectsView: View {
    @Environment(AppStore.self) private var store
    var onSelectProject: () -> Void

    @State private var showCreate = false
    /// The project whose workflow is open.
    @State private var workflowProject: Project?
    /// The project whose channel is open.
    @State private var channelProject: Project?
    /// The project whose page (issues and schedules) is open.
    @State private var detailProject: Project?
    /// The project whose name, color and icon are being edited.
    @State private var editingProject: Project?
    @State private var settingsProject: Project?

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
            .sheet(item: $settingsProject) { project in
                ProjectSettingsView(project: project)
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
            Button {
                settingsProject = project
            } label: {
                SwiftUI.Label("Project Settings", systemImage: "gearshape")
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
                RepoPill(repoUrl: $repoUrl)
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

// MARK: - GitHub repository

/// The repositories of one account that the GitHub App of the team can see.
struct RepoGroup: Hashable {
    let account: String
    let repos: [String]

    /// The groups of a connection to GitHub, by account, without the
    /// suspended installations and the accounts without a repository.
    static func from(_ github: GitHubConnection?) -> [RepoGroup] {
        var byAccount: [String: Set<String>] = [:]
        for inst in github?.installations ?? [] where !inst.suspended {
            byAccount[inst.account, default: []].formUnion(inst.repos ?? [])
        }
        return byAccount
            .filter { !$0.value.isEmpty }
            .map { RepoGroup(account: $0.key, repos: $0.value.sorted { $0.localizedCaseInsensitiveCompare($1) == .orderedAscending }) }
            .sorted { $0.account.localizedCaseInsensitiveCompare($1.account) == .orderedAscending }
    }

    /// The groups whose repositories match what is typed. A value that is one
    /// of the repositories shows them all, so it can be changed to another.
    static func filter(_ groups: [RepoGroup], _ query: String) -> [RepoGroup] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        if q.isEmpty || groups.contains(where: { $0.repos.contains { $0.lowercased() == q } }) { return groups }
        return groups.compactMap { g in
            let repos = g.repos.filter { $0.lowercased().contains(q) }
            return repos.isEmpty ? nil : RepoGroup(account: g.account, repos: repos)
        }
    }

    /// A short name for the current row must not replace its SSH transport.
    static func change(_ draft: String, from selection: String) -> String? {
        let value = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard value != selection else { return nil }
        if value.isEmpty { return "" }
        if !value.contains(":"), value.caseInsensitiveCompare(short(selection)) == .orderedSame {
            return nil
        }

        // Keep the accepted forms in sync with NormalizeRepoURL on the server.
        let patterns = [
            #"^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$"#,
            #"^https://[A-Za-z0-9.-]+(:[0-9]+)?/[A-Za-z0-9_.~/-]+$"#,
            #"^[A-Za-z0-9_][A-Za-z0-9_.-]*@[A-Za-z0-9.-]+:[A-Za-z0-9_.~/-]+$"#,
            #"^ssh://[A-Za-z0-9_.@:-]+/[A-Za-z0-9_.~/-]+$"#,
        ]
        return patterns.contains { value.range(of: $0, options: .regularExpression) != nil } ? value : nil
    }

    /// owner/name of a repository URL of GitHub, else the value as it is.
    static func short(_ value: String) -> String {
        var s = value.trimmingCharacters(in: .whitespaces)
        let prefix = #"^(?:https?://github\.com/|git@github\.com:|ssh://git@github\.com(?::22)?/)"#
        if let range = s.range(of: prefix, options: [.regularExpression, .caseInsensitive]) {
            s.removeSubrange(range)
            while s.hasSuffix("/") { s.removeLast() }
            if s.hasSuffix(".git") { s.removeLast(4) }
        }
        return s
    }
}

/// Picks the GitHub repository of a project: one of the repositories that
/// the GitHub App of the team can see, or one typed as owner/name or a git URL.
struct RepoPickerSheet: View {
    @Binding var selection: String
    @Environment(\.dismiss) private var dismiss

    @State private var draft = ""
    @State private var groups: [RepoGroup] = []
    @State private var loaded = false
    @FocusState private var typing: Bool

    private var trimmed: String { draft.trimmingCharacters(in: .whitespacesAndNewlines) }

    var body: some View {
        let change = RepoGroup.change(draft, from: selection)
        FormSheet(
            title: "GitHub repository",
            submitLabel: "Done",
            canSubmit: change != nil,
            onClose: { dismiss() },
            onSubmit: { choose(trimmed) }
        ) {
            GroupSection {
                HStack(spacing: 10) {
                    Image(systemName: "magnifyingglass")
                        .foregroundStyle(Theme.textSecondary)
                    // An ASCII keyboard: a repository has no Chinese, and the
                    // candidate bar of an input method would cover the list.
                    TextField("Search or type owner/name", text: $draft)
                        .font(.body)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .keyboardType(.asciiCapable)
                        .submitLabel(.done)
                        .focused($typing)
                        .onSubmit { choose(trimmed) }
                    if !draft.isEmpty {
                        Button {
                            draft = ""
                        } label: {
                            Image(systemName: "xmark.circle.fill")
                                .foregroundStyle(Theme.textSecondary)
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel("Clear the text")
                    }
                }
            } footer: {
                Text("Optional. The repository the agents of this project work in.")
            }

            let shown = trimmed == selection ? groups : RepoGroup.filter(groups, draft)
            if change != nil && !trimmed.isEmpty
                && !groups.contains(where: { $0.repos.contains { $0.caseInsensitiveCompare(trimmed) == .orderedSame } }) {
                GroupSection {
                    Button {
                        choose(trimmed)
                    } label: {
                        HStack(spacing: 10) {
                            Image(systemName: "return")
                                .foregroundStyle(Theme.textSecondary)
                            Text("Use “\(trimmed)”")
                                .foregroundStyle(Theme.textPrimary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                        }
                    }
                }
            }
            ForEach(shown, id: \.account) { group in
                GroupSection {
                    ForEach(group.repos, id: \.self) { repo in
                        Button {
                            choose(repo)
                        } label: {
                            HStack {
                                Text(repo.split(separator: "/").last.map(String.init) ?? repo)
                                    .foregroundStyle(Theme.textPrimary)
                                Spacer(minLength: 8)
                                if RepoGroup.short(selection).caseInsensitiveCompare(repo) == .orderedSame {
                                    Image(systemName: "checkmark")
                                        .font(.body.weight(.semibold))
                                        .foregroundStyle(Theme.accent)
                                }
                            }
                        }
                    }
                } header: {
                    Text(group.account)
                }
            }
            if !loaded {
                GroupSection {
                    ProgressView().frame(maxWidth: .infinity)
                }
            } else if groups.isEmpty {
                GroupSection {
                    EmptyView()
                } footer: {
                    Text("To pick from your repositories, connect GitHub in Me › Integrations.")
                }
            }
            if !selection.isEmpty {
                GroupSection {
                    Button("Remove the repository", role: .destructive) { choose("") }
                }
            }
        }
        .presentationDetents([.large])
        .onAppear { draft = selection }
        .task {
            groups = RepoGroup.from(try? await APIClient.shared.github())
            loaded = true
        }
    }

    private func choose(_ value: String) {
        guard let change = RepoGroup.change(value, from: selection) else { return }
        selection = change
        dismiss()
    }
}

/// The GitHub repository of a new project as a pill: a tap opens the picker.
struct RepoPill: View {
    @Binding var repoUrl: String
    @State private var open = false

    var body: some View {
        Button {
            open = true
        } label: {
            PropertyPill(repoUrl.isEmpty ? "GitHub repo" : RepoGroup.short(repoUrl),
                         systemImage: "chevron.left.forwardslash.chevron.right",
                         active: !repoUrl.isEmpty)
        }
        .sheet(isPresented: $open) {
            RepoPickerSheet(selection: $repoUrl)
        }
    }
}
