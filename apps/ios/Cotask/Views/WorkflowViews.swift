import SwiftUI

/// Where the code of a project is on one machine of the user.
struct ProjectRepo: Decodable, Hashable {
    let projectId: String
    /// The user of the machine: two users can send the same daemon id.
    let userId: String
    let daemonId: String
    let root: String
    let baseBranch: String

    enum CodingKeys: String, CodingKey { case projectId, userId, daemonId, root, baseBranch }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String { ((try? c.decodeIfPresent(String.self, forKey: key)) ?? nil) ?? "" }
        projectId = text(.projectId)
        userId = text(.userId)
        daemonId = text(.daemonId)
        root = text(.root)
        baseBranch = text(.baseBranch)
    }
}

enum ProjectResourceKind: String, Codable, CaseIterable, Hashable {
    case gitRepo = "git_repo"
    case localDirectory = "local_directory"

    var label: String {
        switch self {
        case .gitRepo: return "Git repository"
        case .localDirectory: return "Local directory"
        }
    }
}

enum ResourceExecutionMode: String, Codable, CaseIterable, Hashable {
    case worktree = "worktree"
    case inPlace = "in_place"

    var label: String {
        switch self {
        case .worktree: return "Worktree"
        case .inPlace: return "In place"
        }
    }
}

struct ProjectResource: Decodable, Identifiable, Hashable {
    let id: String
    let projectId: String
    let kind: ProjectResourceKind
    let name: String
    let repoUrl: String
    let baseBranch: String
    let sparsePaths: [String]
    let userId: String?
    let daemonId: String?
    let localPath: String
    let executionMode: ResourceExecutionMode
    let isPrimary: Bool
    let position: Int

    enum CodingKeys: String, CodingKey {
        case id, projectId, kind, name, repoUrl, baseBranch, sparsePaths
        case userId, daemonId, localPath, executionMode, isPrimary, position
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String { ((try? c.decodeIfPresent(String.self, forKey: key)) ?? nil) ?? "" }
        id = try c.decode(String.self, forKey: .id)
        projectId = text(.projectId)
        kind = try c.decode(ProjectResourceKind.self, forKey: .kind)
        name = text(.name)
        repoUrl = text(.repoUrl)
        baseBranch = text(.baseBranch)
        sparsePaths = (try? c.decodeIfPresent([String].self, forKey: .sparsePaths)) ?? []
        userId = try? c.decodeIfPresent(String.self, forKey: .userId)
        daemonId = try? c.decodeIfPresent(String.self, forKey: .daemonId)
        localPath = text(.localPath)
        executionMode = (try? c.decodeIfPresent(ResourceExecutionMode.self, forKey: .executionMode)) ?? .worktree
        isPrimary = (try? c.decodeIfPresent(Bool.self, forKey: .isPrimary)) ?? false
        position = (try? c.decodeIfPresent(Int.self, forKey: .position)) ?? 0
    }
}

extension APIClient {
    /// Changes the line of a state. An empty string clears an id.
    func updateState(id: String, fields: [String: String]) async throws -> ProjectState {
        try await send(.PATCH, "/states/\(id)", body: fields, as: ProjectState.self)
    }

    func createState(projectId: String, name: String, category: TaskStatus) async throws -> ProjectState {
        try await send(
            .POST, "/projects/\(projectId)/states",
            body: ["name": name, "category": category.rawValue], as: ProjectState.self
        )
    }

    func deleteState(id: String) async throws {
        try await sendNoContent(.DELETE, "/states/\(id)")
    }

    /// Installs the standard state table and makes the agent the owner.
    func installTable(projectId: String, agentId: String) async throws -> [ProjectState] {
        try await send(.POST, "/projects/\(projectId)/table/install", body: ["agentId": agentId], as: [ProjectState].self)
    }

    func projectRepos(projectId: String) async throws -> [ProjectRepo] {
        try await send(.GET, "/projects/\(projectId)/repos", as: [ProjectRepo].self)
    }

    /// Sets the path on a machine of the caller. An empty root removes it.
    func setProjectRepo(projectId: String, daemonId: String, root: String, baseBranch: String) async throws -> [ProjectRepo] {
        try await send(
            .POST, "/projects/\(projectId)/repos",
            body: ["daemonId": daemonId, "root": root, "baseBranch": baseBranch], as: [ProjectRepo].self
        )
    }

    func projectResources(projectId: String) async throws -> [ProjectResource] {
        try await send(.GET, "/projects/\(projectId)/resources", as: [ProjectResource].self)
    }

    func createProjectResource(projectId: String, body: [String: AnyEncodable]) async throws -> ProjectResource {
        try await send(.POST, "/projects/\(projectId)/resources", body: body, as: ProjectResource.self)
    }

    func updateProjectResource(projectId: String, resourceId: String, body: [String: AnyEncodable]) async throws -> ProjectResource {
        try await send(.PATCH, "/projects/\(projectId)/resources/\(resourceId)", body: body, as: ProjectResource.self)
    }

    func deleteProjectResource(projectId: String, resourceId: String) async throws {
        try await sendNoContent(.DELETE, "/projects/\(projectId)/resources/\(resourceId)")
    }
}

extension AppStore {
    /// The settings of a project belong to the owners and the admins of the team.
    var canManageTeam: Bool {
        guard let role = currentTeam?.role else { return false }
        return role == .owner || role == .admin
    }
}

/// The process of a project: who works on a task in each state, the owner of
/// its tasks, and where its code is.
struct WorkflowView: View {
    let projectId: String

    @Environment(AppStore.self) private var app
    @State private var project: Project?
    @State private var states: [ProjectState] = []
    @State private var agents: [Agent] = []
    @State private var skills: [Skill] = []
    @State private var runtimes: [Runtime] = []
    @State private var repos: [ProjectRepo] = []
    @State private var resources: [ProjectResource] = []
    @State private var loaded = false
    @State private var busy = false
    @State private var errorMessage: String?
    @State private var standardAgentId = ""
    @State private var editingLine: ProjectState?
    @State private var addingState = false
    @State private var newStateName = ""
    @State private var addingResource = false
    @State private var editingResource: ProjectResource?

    private let api = APIClient.shared
    private var readOnly: Bool { !app.canManageTeam }
    private var usesTable: Bool { states.hasHandlers }
    private var meId: String? {
        if case .authenticated(let user) = app.phase { return user.id }
        return nil
    }

    /// The agents that a picker offers: those the user may bind, and the one bound now.
    private func bindable(_ current: String?) -> [Agent] {
        agents.filter { !$0.isArchived && ($0.canBind || $0.id == current) }
    }

    var body: some View {
        ZStack {
            Theme.groupedBackground.ignoresSafeArea()
            if loaded {
                form
            } else {
                ProgressView().tint(Theme.textSecondary)
            }
        }
        .navigationTitle("Workflow")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
        .sheet(item: $editingLine) { state in
            StateLineEditor(
                state: state, states: states, agents: bindable(state.agentId), skills: skills
            ) { fields in
                await save { _ = try await api.updateState(id: state.id, fields: fields) }
            } onDelete: {
                await save { try await api.deleteState(id: state.id) }
            }
        }
        .alert("New state", isPresented: $addingState) {
            TextField("Name", text: $newStateName)
            Button("Add") {
                let name = newStateName.trimmingCharacters(in: .whitespacesAndNewlines)
                newStateName = ""
                guard !name.isEmpty else { return }
                _Concurrency.Task {
                    await save { _ = try await api.createState(projectId: projectId, name: name, category: .inProgress) }
                }
            }
            Button("Cancel", role: .cancel) { newStateName = "" }
        }
        .sheet(isPresented: $addingResource) {
            ProjectResourceEditorSheet(
                existing: nil,
                canManageTeam: app.canManageTeam,
                machines: machines,
                onSave: { body in
                    try await saveThrowing {
                        _ = try await api.createProjectResource(projectId: projectId, body: body)
                    }
                },
                onDelete: nil
            )
        }
        .sheet(item: $editingResource) { res in
            ProjectResourceEditorSheet(
                existing: res,
                canManageTeam: app.canManageTeam,
                machines: machines
            ) { body in
                try await saveThrowing {
                    _ = try await api.updateProjectResource(projectId: projectId, resourceId: res.id, body: body)
                }
            } onDelete: {
                try await saveThrowing {
                    try await api.deleteProjectResource(projectId: projectId, resourceId: res.id)
                }
            }
        }
    }

    private var form: some View {
        List {
            if let errorMessage {
                ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
            }
            checklist
            if readOnly {
                GroupSection {
                    Text("You can read the workflow of this project. An owner or an admin of the team changes it.")
                        .font(.footnote)
                        .foregroundStyle(Theme.textSecondary)
                }
            }
            if !usesTable && !readOnly { startSection }
            ownerSection
            stateTable
            repoSection
            resourcesSection
            WorkflowLibrarySection(projectId: projectId, agents: agents, readOnly: readOnly)
        }
        .groupedListStyle()
        .disabled(busy)
    }

    // MARK: - Sections

    private var checklist: some View {
        GroupSection("Set up") {
            step("Connect a machine", done: runtimes.contains { $0.isOnline })
            step("Give a state a handler", done: usesTable)
            step("Choose an owner", done: project?.ownerAgentId != nil)
            step("Set the repository (optional)", done: !(project?.repoUrl ?? "").isEmpty || !repos.isEmpty || !resources.isEmpty)
        }
    }

    private func step(_ title: String, done: Bool) -> some View {
        HStack(spacing: 8) {
            Image(systemName: done ? "checkmark.circle.fill" : "circle")
                .foregroundStyle(done ? Theme.status(.done) : Theme.textSecondary)
            Text(title)
                .font(.footnote)
                .foregroundStyle(done ? Theme.textSecondary : Theme.textPrimary)
        }
    }

    private var startSection: some View {
        GroupSection("Use the standard process") {
            Text("The owner makes the request clear with you in Backlog. Then an agent builds, an agent reviews, the owner accepts, and an agent merges.")
                .font(.footnote)
                .foregroundStyle(Theme.textSecondary)
            AgentPicker(title: "Agent", agents: bindable(nil), selection: $standardAgentId, emptyTitle: "Choose an agent")
            Button("Use the standard process") {
                let agentId = standardAgentId
                _Concurrency.Task {
                    await save { _ = try await api.installTable(projectId: projectId, agentId: agentId) }
                }
            }
            .disabled(standardAgentId.isEmpty)
        }
    }

    @ViewBuilder
    private var ownerSection: some View {
        if let project {
            GroupSection {
                AgentPicker(title: "Owner", agents: bindable(project.ownerAgentId), selection: Binding(
                    get: { project.ownerAgentId ?? "" },
                    set: { id in
                        _Concurrency.Task {
                            await save {
                                _ = try await api.updateProject(id: project.id, fields: ["ownerAgentId": AnyEncodable(id)])
                            }
                        }
                    }
                ), emptyTitle: "No owner")
                Toggle("The owner can approve and move a task by itself", isOn: Binding(
                    get: { project.ownerMayMerge ?? false },
                    set: { value in
                        _Concurrency.Task {
                            await save {
                                _ = try await api.updateProject(id: project.id, fields: ["ownerMayMerge": AnyEncodable(value)])
                            }
                        }
                    }
                ))
                .tint(Theme.accent)
            } header: {
                Text("Owner")
            } footer: {
                Text("The owner answers your comments on the issue and takes over when an agent is blocked. Without approval, a task in a state that the owner handles waits for you to move it.")
            }
            .disabled(readOnly)

            GroupSection {
                Picker("PR merge policy", selection: Binding(
                    get: { project.effectivePRMergePolicy },
                    set: { policy in
                        _Concurrency.Task {
                            await save {
                                _ = try await api.updateProject(
                                    id: project.id,
                                    fields: ["prMergePolicy": AnyEncodable(policy.rawValue)]
                                )
                            }
                        }
                    }
                )) {
                    ForEach(PRMergePolicy.allCases) { policy in
                        Text(policy.title).tag(policy)
                    }
                }
            } header: {
                Text("PR merge policy")
            } footer: {
                Text("What happens when the linked pull request of an issue merges. Individual issues can override this.")
            }
            .disabled(readOnly)

            GroupSection {
                AgentPicker(title: "Bot", agents: bindable(project.botAgentId), selection: Binding(
                    get: { project.botAgentId ?? "" },
                    set: { id in
                        _Concurrency.Task {
                            await save {
                                _ = try await api.updateProject(id: project.id, fields: ["botAgentId": AnyEncodable(id)])
                            }
                        }
                    }
                ), emptyTitle: "No bot")
            } header: {
                Text("Bot")
            } footer: {
                Text("The bot manages the project from its channel: it creates and moves issues and proposes changes of these settings. It does not write code.")
            }
            .disabled(readOnly)
        }
    }

    private var stateTable: some View {
        GroupSection {
            ForEach(states) { state in
                Button {
                    editingLine = state
                } label: {
                    StateLineRow(state: state, states: states, agents: agents, skills: skills)
                }
                .disabled(readOnly)
            }
            if !readOnly {
                Button {
                    addingState = true
                } label: {
                    SwiftUI.Label("Add a state", systemImage: "plus")
                        .font(.footnote)
                }
            }
        } header: {
            Text("States")
        } footer: {
            Text("Who works on an issue in each state. A state with no handler waits for you.")
        }
    }

    private var repoSection: some View {
        GroupSection {
            if let project {
                GitHubRepoRow(project: project) { url, branch in
                    await save {
                        _ = try await api.updateProject(
                            id: projectId,
                            fields: ["repoUrl": AnyEncodable(url), "repoBranch": AnyEncodable(branch)]
                        )
                    }
                }
                .id("\(project.repoUrl ?? ""):\(project.repoBranch ?? "")")
            }
            if machines.isEmpty {
                Text("No machine is connected.")
                    .font(.footnote)
                    .foregroundStyle(Theme.textSecondary)
            }
            ForEach(machines, id: \.daemonId) { machine in
                RepoRow(
                    name: machine.name,
                    repo: repos.first { $0.daemonId == machine.daemonId && $0.userId == meId }
                ) { root, base in
                    await save {
                        repos = try await api.setProjectRepo(
                            projectId: projectId, daemonId: machine.daemonId, root: root, baseBranch: base
                        )
                    }
                }
            }
        } header: {
            Text("Repository")
        } footer: {
            Text("Each issue gets a git worktree of the code. A machine clones the GitHub repository with its own git credentials; a local folder of a machine wins on that machine.")
        }
    }

    private var resourcesSection: some View {
        GroupSection {
            if resources.isEmpty {
                Text("No project resources configured yet.")
                    .font(.footnote)
                    .foregroundStyle(Theme.textSecondary)
            } else {
                ForEach(resources) { res in
                    let editable = res.kind == .localDirectory || app.canManageTeam
                    Button {
                        if editable { editingResource = res }
                    } label: {
                        ProjectResourceRow(resource: res, machines: machines)
                    }
                    .disabled(!editable)
                }
            }
            if app.canManageTeam || !machines.isEmpty {
                Button {
                    addingResource = true
                } label: {
                    SwiftUI.Label("Add resource", systemImage: "plus")
                        .font(.footnote)
                }
            }
        } header: {
            Text("Project resources")
        } footer: {
            Text("Git repositories are shared with the team and support sparse paths. Local directories belong to your machine and support worktree or in-place execution.")
        }
    }

    /// The machines of the user, one per daemon.
    private var machines: [WorkflowMachine] {
        var seen = Set<String>()
        var out: [WorkflowMachine] = []
        for r in runtimes where !seen.contains(r.daemonId) {
            seen.insert(r.daemonId)
            out.append(WorkflowMachine(daemonId: r.daemonId, name: r.name.isEmpty ? r.daemonId : r.name))
        }
        return out
    }

    // MARK: - Data

    private func load() async {
        do {
            async let projects = api.projects(includeArchived: true)
            async let states = api.projectStates(projectId: projectId)
            async let agents = api.agents()
            async let skills = api.skills()
            async let runtimes = api.runtimes()
            async let repos = api.projectRepos(projectId: projectId)
            async let resources = api.projectResources(projectId: projectId)
            project = try await projects.first { $0.id == projectId }
            self.states = try await states.sorted { $0.position < $1.position }
            self.agents = (try? await agents) ?? []
            self.skills = (try? await skills) ?? []
            self.runtimes = (try? await runtimes) ?? []
            self.repos = (try? await repos) ?? []
            self.resources = try await resources
            if standardAgentId.isEmpty {
                standardAgentId = (bindable(nil).first { $0.isOnline } ?? bindable(nil).first)?.id ?? ""
            }
        } catch APIError.unauthorized {
            await app.handleUnauthorized()
        } catch {
            errorMessage = message(error)
        }
        loaded = true
    }

    private func save(_ block: () async throws -> Void) async {
        busy = true
        defer { busy = false }
        do {
            try await block()
            await load()
            await app.data.loadStates(projectId: projectId)
            await app.data.reloadProjects()
        } catch {
            errorMessage = message(error)
        }
    }

    private func saveThrowing(_ block: () async throws -> Void) async throws {
        busy = true
        defer { busy = false }
        do {
            try await block()
            await load()
            await app.data.loadStates(projectId: projectId)
            await app.data.reloadProjects()
        } catch {
            errorMessage = message(error)
            throw error
        }
    }
}

/// One line of the state table, in words.
private struct StateLineRow: View {
    let state: ProjectState
    let states: [ProjectState]
    let agents: [Agent]
    let skills: [Skill]

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                StatusIcon(status: state.category, size: 13)
                Text(state.name)
                    .font(.body)
                    .foregroundStyle(Theme.textPrimary)
                Spacer(minLength: 4)
                if state.handler == "agent" {
                    AgentIconTile(provider: handlerAgent?.provider, size: 18)
                }
                Text(handlerText)
                    .font(.caption)
                    .foregroundStyle(state.handler.isEmpty ? Theme.textSecondary : Theme.accent)
            }
            let moves = [
                states.state(state.nextStateId).map { "next: \($0.name)" },
                states.state(state.backStateId).map { "back: \($0.name)" },
            ].compactMap { $0 }
            if let skill = skills.first(where: { $0.id == state.skillId }) {
                Text(([skill.name] + moves).joined(separator: " · "))
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            } else if !moves.isEmpty {
                Text(moves.joined(separator: " · "))
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
        }
    }

    private var handlerAgent: Agent? { agents.first { $0.id == state.agentId } }

    private var handlerText: String {
        switch state.handler {
        case "owner": return "Owner"
        case "agent": return handlerAgent?.label ?? "An agent"
        default: return state.category == .done || state.category == .canceled ? "End" : "A person"
        }
    }
}

/// Edits the line of a state: its handler, skill, next and back state.
private struct StateLineEditor: View {
    let state: ProjectState
    let states: [ProjectState]
    let agents: [Agent]
    let skills: [Skill]
    let onSave: ([String: String]) async -> Void
    let onDelete: () async -> Void

    @Environment(\.dismiss) private var dismiss
    /// "", "owner" or "agent:<id>".
    @State private var handler = ""
    @State private var skillId = ""
    @State private var nextId = ""
    @State private var backId = ""
    @State private var name = ""
    @State private var confirmingDelete = false

    var body: some View {
        FormSheet(
            title: state.name,
            canSubmit: handler.isEmpty || !skillId.isEmpty,
            onClose: { dismiss() },
            onSubmit: {
                let fields = fieldsToSave()
                _Concurrency.Task {
                    await onSave(fields)
                    dismiss()
                }
            }
        ) {
            GroupSection("Name") {
                TextField("Name", text: $name)
            }
            GroupSection("Handler") {
                AgentPicker(title: "Handler", agents: agents, selection: $handler,
                            emptyTitle: "Nobody — a person decides", isHandler: true)
                Picker("Skill", selection: $skillId) {
                    Text(handler.isEmpty ? "—" : "Choose a skill").tag("")
                    ForEach(skills) { Text($0.name).tag($0.id) }
                }
                .disabled(handler.isEmpty)
            }
            GroupSection {
                Picker("Next", selection: $nextId) {
                    Text("—").tag("")
                    ForEach(states.filter { $0.id != state.id }) { Text($0.name).tag($0.id) }
                }
                Picker("Back", selection: $backId) {
                    Text("—").tag("")
                    ForEach(states.filter { $0.id != state.id }) { Text($0.name).tag($0.id) }
                }
            } header: {
                Text("Moves")
            } footer: {
                Text("Done moves the issue to Next; changes sends it Back.")
            }
            GroupSection {
                Button("Delete state", role: .destructive) { confirmingDelete = true }
            } footer: {
                // The server refuses a line with a handler and no skill.
                if !handler.isEmpty && skillId.isEmpty {
                    Text("Choose a skill for the handler to save.")
                }
            }
        }
        .confirmationDialog("Delete \(state.name)?", isPresented: $confirmingDelete, titleVisibility: .visible) {
            Button("Delete", role: .destructive) {
                _Concurrency.Task {
                    await onDelete()
                    dismiss()
                }
            }
        }
        .onAppear {
            name = state.name
            handler = state.handler == "agent" ? "agent:\(state.agentId ?? "")" : state.handler
            skillId = state.skillId ?? ""
            nextId = state.nextStateId ?? ""
            backId = state.backStateId ?? ""
        }
    }

    private func fieldsToSave() -> [String: String] {
        let agentId = handler.hasPrefix("agent:") ? String(handler.dropFirst("agent:".count)) : ""
        var fields: [String: String] = [
            "handler": agentId.isEmpty ? handler : "agent",
            "agentId": agentId,
            "skillId": handler.isEmpty ? "" : skillId,
            "nextStateId": nextId,
            "backStateId": backId,
        ]
        let trimmed = name.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty && trimmed != state.name { fields["name"] = trimmed }
        return fields
    }
}

/// The GitHub repository of the project: owner/name, an https or an ssh URL.
private struct GitHubRepoRow: View {
    let project: Project
    let onSave: (String, String) async -> Void

    @State private var url = ""
    @State private var base = ""
    @State private var picking = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            SwiftUI.Label("GitHub repository", systemImage: "chevron.left.forwardslash.chevron.right")
                .font(.footnote.weight(.medium))
                .foregroundStyle(Theme.textPrimary)
            Button {
                picking = true
            } label: {
                HStack {
                    Text(url.isEmpty ? "Choose a repository" : RepoGroup.short(url))
                        .font(.footnote.monospaced())
                        .foregroundStyle(url.isEmpty ? Theme.textSecondary : Theme.textPrimary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                    Spacer(minLength: 8)
                    Image(systemName: "chevron.up.chevron.down")
                        .font(.caption)
                        .foregroundStyle(Theme.textSecondary)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("GitHub repository, \(url.isEmpty ? "none" : RepoGroup.short(url))")
            .sheet(isPresented: $picking) {
                // A repository is saved when it is picked, with the branch as it is.
                RepoPickerSheet(selection: Binding(get: { url }, set: { picked in
                    url = picked
                    let b = base.trimmingCharacters(in: .whitespaces)
                    _Concurrency.Task { await onSave(picked, b) }
                }))
            }
            HStack {
                TextField("base branch", text: $base)
                    .font(.footnote.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Button("Save") {
                    let u = url.trimmingCharacters(in: .whitespaces)
                    let b = base.trimmingCharacters(in: .whitespaces)
                    _Concurrency.Task { await onSave(u, b) }
                }
                .font(.footnote.weight(.medium))
                .disabled(url == (project.repoUrl ?? "") && base == (project.repoBranch ?? ""))
            }
        }
        .onAppear {
            url = project.repoUrl ?? ""
            base = project.repoBranch ?? ""
        }
    }
}

/// The repository path and base branch of the project on one machine.
private struct RepoRow: View {
    let name: String
    let repo: ProjectRepo?
    let onSave: (String, String) async -> Void

    @State private var root = ""
    @State private var base = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(name)
                .font(.footnote.weight(.medium))
                .foregroundStyle(Theme.textPrimary)
            TextField("/path/to/the/repository", text: $root)
                .font(.footnote.monospaced())
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
            HStack {
                TextField("base branch", text: $base)
                    .font(.footnote.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                Button("Save") {
                    let r = root.trimmingCharacters(in: .whitespaces)
                    let b = base.trimmingCharacters(in: .whitespaces)
                    _Concurrency.Task { await onSave(r, b) }
                }
                .font(.footnote.weight(.medium))
                .disabled(root == (repo?.root ?? "") && base == (repo?.baseBranch ?? ""))
            }
        }
        .onAppear {
            root = repo?.root ?? ""
            base = repo?.baseBranch ?? ""
        }
    }
}

private struct WorkflowMachine: Hashable {
    let daemonId: String
    let name: String
}

private struct ProjectResourceRow: View {
    let resource: ProjectResource
    let machines: [WorkflowMachine]

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Image(systemName: resource.kind == .gitRepo ? "arrow.triangle.branch" : "folder")
                    .font(.caption)
                    .foregroundStyle(resource.kind == .gitRepo ? Theme.accent : Theme.textSecondary)
                Text(resource.name)
                    .font(.body)
                    .foregroundStyle(Theme.textPrimary)
                if resource.isPrimary {
                    Text("primary")
                        .font(.caption2.weight(.medium))
                        .foregroundStyle(Theme.accent)
                }
                Spacer(minLength: 4)
                Text(resource.executionMode.label)
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
            Text(targetSummary)
                .font(.caption.monospaced())
                .foregroundStyle(Theme.textSecondary)
                .lineLimit(1)
                .truncationMode(.middle)
            if !metaSummary.isEmpty {
                Text(metaSummary)
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
        }
    }

    private var targetSummary: String {
        if resource.kind == .gitRepo {
            return resource.repoUrl
        }
        let daemonLabel = machines.first(where: { $0.daemonId == resource.daemonId })?.name ?? resource.daemonId ?? ""
        return daemonLabel.isEmpty ? resource.localPath : "\(daemonLabel): \(resource.localPath)"
    }

    private var metaSummary: String {
        var parts: [String] = []
        if !resource.baseBranch.isEmpty { parts.append("branch: \(resource.baseBranch)") }
        if !resource.sparsePaths.isEmpty { parts.append("sparse: \(resource.sparsePaths.joined(separator: ", "))") }
        return parts.joined(separator: " · ")
    }
}

private struct ProjectResourceEditorSheet: View {
    let existing: ProjectResource?
    let canManageTeam: Bool
    let machines: [WorkflowMachine]
    let onSave: ([String: AnyEncodable]) async throws -> Void
    let onDelete: (() async throws -> Void)?

    @Environment(\.dismiss) private var dismiss
    @State private var kind: ProjectResourceKind = .gitRepo
    @State private var name = ""
    @State private var repoUrl = ""
    @State private var localPath = ""
    @State private var daemonId = ""
    @State private var baseBranch = ""
    @State private var sparseText = ""
    @State private var executionMode: ResourceExecutionMode = .worktree
    @State private var isPrimary = false
    @State private var submitting = false
    @State private var errorMessage: String?
    @State private var confirmingDelete = false

    private var canSubmit: Bool {
        let trimmedName = name.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedName.isEmpty, !submitting else { return false }
        if kind == .gitRepo {
            return !repoUrl.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }
        return !daemonId.isEmpty && !localPath.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        FormSheet(
            title: existing == nil ? "New resource" : existing!.name,
            canSubmit: canSubmit,
            onClose: { dismiss() },
            onSubmit: {
                let payload = buildPayload()
                submitting = true
                errorMessage = nil
                _Concurrency.Task {
                    defer { submitting = false }
                    do {
                        try await onSave(payload)
                        dismiss()
                    } catch {
                        errorMessage = error.localizedDescription
                    }
                }
            }
        ) {
            if let errorMessage {
                ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
            }
            if existing == nil {
                GroupSection("Kind") {
                    Picker("Kind", selection: $kind) {
                        if canManageTeam {
                            Text(ProjectResourceKind.gitRepo.label).tag(ProjectResourceKind.gitRepo)
                        }
                        Text(ProjectResourceKind.localDirectory.label).tag(ProjectResourceKind.localDirectory)
                    }
                    .onChange(of: kind) { _, next in
                        if next == .gitRepo { executionMode = .worktree }
                    }
                }
            }
            GroupSection("Details") {
                TextField("Name", text: $name)
                if kind == .gitRepo {
                    TextField("owner/name or git URL", text: $repoUrl)
                        .font(.footnote.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                } else {
                    Picker("Machine", selection: $daemonId) {
                        if machines.isEmpty {
                            Text("No connected machine").tag("")
                        }
                        ForEach(machines, id: \.daemonId) { m in
                            Text(m.name).tag(m.daemonId)
                        }
                    }
                    TextField("/absolute/path/to/directory", text: $localPath)
                        .font(.footnote.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Picker("Execution mode", selection: $executionMode) {
                        ForEach(ResourceExecutionMode.allCases, id: \.self) { m in
                            Text(m.label).tag(m)
                        }
                    }
                    .onChange(of: executionMode) { _, next in
                        if next == .inPlace { sparseText = "" }
                    }
                }
                TextField("Base branch (optional)", text: $baseBranch)
                    .font(.footnote.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField(
                    executionMode == .inPlace ? "Sparse paths not supported in place" : "Sparse paths (comma-separated)",
                    text: $sparseText
                )
                    .font(.footnote.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .disabled(executionMode == .inPlace)
                Toggle("Primary resource", isOn: $isPrimary)
                    .tint(Theme.accent)
            }
            if onDelete != nil {
                GroupSection {
                    Button("Delete resource", role: .destructive) { confirmingDelete = true }
                        .disabled(submitting)
                }
            }
        }
        .confirmationDialog("Delete \(existing?.name ?? "resource")?", isPresented: $confirmingDelete, titleVisibility: .visible) {
            Button("Delete", role: .destructive) {
                guard let onDelete else { return }
                submitting = true
                errorMessage = nil
                _Concurrency.Task {
                    defer { submitting = false }
                    do {
                        try await onDelete()
                        dismiss()
                    } catch {
                        errorMessage = error.localizedDescription
                    }
                }
            }
        }
        .onAppear {
            if let existing {
                kind = existing.kind
                name = existing.name
                repoUrl = existing.repoUrl
                localPath = existing.localPath
                daemonId = existing.daemonId ?? machines.first?.daemonId ?? ""
                baseBranch = existing.baseBranch
                sparseText = existing.sparsePaths.joined(separator: ", ")
                executionMode = existing.executionMode
                isPrimary = existing.isPrimary
            } else {
                kind = canManageTeam ? .gitRepo : .localDirectory
                daemonId = machines.first?.daemonId ?? ""
                executionMode = .worktree
            }
        }
    }

    private func buildPayload() -> [String: AnyEncodable] {
        let sparse: [String] = executionMode == .inPlace
            ? []
            : sparseText
                .split(whereSeparator: { $0 == "," || $0 == "\n" })
                .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
                .filter { !$0.isEmpty }
        var body: [String: AnyEncodable] = [
            "name": AnyEncodable(name.trimmingCharacters(in: .whitespacesAndNewlines)),
            "baseBranch": AnyEncodable(baseBranch.trimmingCharacters(in: .whitespacesAndNewlines)),
            "sparsePaths": AnyEncodable(sparse),
        ]
        if existing != nil || isPrimary {
            body["isPrimary"] = AnyEncodable(isPrimary)
        }
        if existing == nil {
            body["kind"] = AnyEncodable(kind.rawValue)
        }
        if kind == .gitRepo {
            body["repoUrl"] = AnyEncodable(repoUrl.trimmingCharacters(in: .whitespacesAndNewlines))
            body["executionMode"] = AnyEncodable(ResourceExecutionMode.worktree.rawValue)
        } else {
            body["daemonId"] = AnyEncodable(daemonId)
            body["localPath"] = AnyEncodable(localPath.trimmingCharacters(in: .whitespacesAndNewlines))
            body["executionMode"] = AnyEncodable(executionMode.rawValue)
        }
        return body
    }
}
