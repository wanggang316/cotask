import SwiftUI

/// The agents of the team, the machines of the user, and the connect command
/// of a new machine.
struct AgentsView: View {
    @Environment(AppStore.self) private var app
    @State private var agents: [Agent] = []
    @State private var runtimes: [Runtime] = []
    @State private var showArchived = false
    @State private var creating = false
    @State private var errorMessage: String?
    @State private var loaded = false
    @State private var renaming: MachineGroup?
    @State private var newName = ""

    private let api = APIClient.shared

    var body: some View {
        ZStack {
            Theme.groupedBackground.ignoresSafeArea()
            List {
                if let errorMessage {
                    ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                }
                GroupSection {
                    ConnectMachineCard()
                }
                if machines.isEmpty && loaded {
                    GroupSection {
                        Text("No machine is connected. Connect a machine, then its coding CLIs show here as agents.")
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                    }
                }
                ForEach(machines) { machine in
                    GroupSection {
                        MachineRow(
                            machine: machine,
                            onRename: { renaming = machine; newName = machine.name },
                            onDisconnect: { await disconnect(machine) }
                        )
                        ForEach(machine.agents) { agent in
                            NavigationLink {
                                AgentDetailView(agentId: agent.id, runtimes: runtimes) { await load() }.hidesTabBar()
                            } label: {
                                AgentRow(agent: agent)
                            }
                        }
                        if machine.agents.isEmpty {
                            Text(showArchived ? "No agents on this machine." : "No active agents on this machine.")
                                .font(.footnote)
                                .foregroundStyle(Theme.textSecondary)
                        }
                    }
                }
                if agents.contains(where: \.isArchived) {
                    GroupSection {
                        Toggle("Show archived", isOn: $showArchived)
                            .tint(Theme.accent)
                    }
                }
            }
            .groupedListStyle()
        }
        .navigationTitle("Agents")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    creating = true
                } label: {
                    Image(systemName: "plus")
                }
                .disabled(runtimes.isEmpty)
                .accessibilityLabel("New agent")
            }
        }
        .sheet(isPresented: $creating) {
            AgentEditSheet(agent: nil, runtimes: runtimes) { input in
                do {
                    _ = try await api.createAgent(input)
                    await load()
                    return nil
                } catch {
                    return message(error)
                }
            }
        }
        .alert("Rename machine", isPresented: Binding(
            get: { renaming != nil },
            set: { if !$0 { renaming = nil } }
        ), presenting: renaming) { machine in
            TextField(machine.deviceName.isEmpty ? "Machine name" : machine.deviceName, text: $newName)
            Button("Save") {
                _Concurrency.Task { await rename(machine, to: newName) }
            }
            Button("Cancel", role: .cancel) {}
        } message: { machine in
            Text(machine.deviceName.isEmpty
                ? "The name shows on this machine's agents."
                : "Leave it empty to use the device name, \(machine.deviceName).")
        }
        .task { await load() }
        .refreshable { await load() }
    }

    private var visibleAgents: [Agent] {
        agents.filter { showArchived || !$0.isArchived }
    }

    /// The agents, grouped by the machine that they run on.
    private var machines: [MachineGroup] {
        MachineGroup.group(runtimes: runtimes, agents: visibleAgents)
    }

    private func load() async {
        do {
            async let agents = api.agents(includeArchived: true)
            async let runtimes = api.runtimes()
            self.agents = try await agents
            self.runtimes = try await runtimes
        } catch APIError.unauthorized {
            await app.handleUnauthorized()
        } catch {
            errorMessage = message(error)
        }
        loaded = true
    }

    private func disconnect(_ machine: MachineGroup) async {
        do {
            try await api.disconnectMachine(daemonId: machine.id)
            await load()
        } catch {
            errorMessage = message(error)
        }
    }

    private func rename(_ machine: MachineGroup, to name: String) async {
        do {
            runtimes = try await api.renameMachine(
                daemonId: machine.id,
                name: name.trimmingCharacters(in: .whitespacesAndNewlines)
            )
            await load()
        } catch {
            errorMessage = message(error)
        }
    }
}

func message(_ error: Error) -> String {
    (error as? APIError)?.errorDescription ?? error.localizedDescription
}

private struct OnlineDot: View {
    let online: Bool
    var body: some View {
        Circle()
            .fill(online ? Theme.status(.done) : Theme.textSecondary.opacity(0.6))
            .frame(width: 8, height: 8)
            .accessibilityLabel(online ? "Online" : "Offline")
    }
}

private struct AgentRow: View {
    let agent: Agent

    var body: some View {
        HStack(spacing: 10) {
            AgentIconTile(provider: agent.provider)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(agent.name)
                        .font(.body)
                        .foregroundStyle(Theme.textPrimary)
                    if !agent.isArchived { OnlineDot(online: agent.isOnline) }
                }
                Text(agent.provider)
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
            Spacer(minLength: 4)
            Text(agent.statusText)
                .font(.caption)
                .foregroundStyle(agent.status == "working" ? Theme.accent : Theme.textSecondary)
        }
        .opacity(agent.isArchived ? 0.6 : 1)
    }
}

/// The first row of a machine: its name, its agent CLIs, whether it is
/// online, and what its owner can do with it.
private struct MachineRow: View {
    let machine: MachineGroup
    let onRename: () -> Void
    let onDisconnect: () async -> Void
    @State private var confirming = false

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: machine.symbolName)
                .foregroundStyle(Theme.textSecondary)
                .frame(width: 28, height: 28)
                .accessibilityLabel(machine.kindLabel)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(machine.displayName)
                        .font(.body.weight(.semibold))
                        .foregroundStyle(Theme.textPrimary)
                        .lineLimit(1)
                    OnlineDot(online: machine.isOnline)
                }
                Text(subtitle)
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
                    .lineLimit(2)
            }
            Spacer(minLength: 4)
            if machine.isMine {
                Text(machine.isOnline ? "online" : "last seen \(TimeFormatting.short(machine.lastSeenAt ?? ""))")
                    .font(.caption)
                    .foregroundStyle(machine.isOnline ? Theme.status(.done) : Theme.textSecondary)
                Menu {
                    Button {
                        onRename()
                    } label: {
                        SwiftUI.Label("Rename", systemImage: "pencil")
                    }
                    if machine.isConnected {
                        Button(role: .destructive) {
                            confirming = true
                        } label: {
                            SwiftUI.Label("Disconnect", systemImage: "powerplug")
                        }
                    }
                } label: {
                    Image(systemName: "ellipsis.circle")
                        .foregroundStyle(Theme.textSecondary)
                        .frame(width: 28, height: 28)
                        .contentShape(Rectangle())
                }
                .accessibilityLabel("Machine actions")
            }
        }
        .confirmationDialog(
            "Disconnect this machine?",
            isPresented: $confirming,
            titleVisibility: .visible
        ) {
            Button("Disconnect", role: .destructive) {
                _Concurrency.Task { await onDisconnect() }
            }
        } message: {
            Text("Its daemon stops working until you connect the machine again.")
        }
    }

    /// The agent CLIs of the machine with their versions.
    private var subtitle: String {
        guard machine.isMine else { return "Shared with the team" }
        return machine.runtimes
            .map { $0.version.isEmpty ? $0.provider : "\($0.provider) v\($0.version)" }
            .joined(separator: " · ")
    }
}

/// The connect command of one machine. The server makes its token when the
/// person asks for the command: the token works one time, for a short time.
private struct ConnectMachineCard: View {
    /// Installs the CLI from the Homebrew tap that each release of main updates.
    static let installCommand = "brew install wanggang316/tap/cotask"

    @State private var command: String?
    @State private var installCopied = false
    @State private var copied = false
    @State private var working = false
    @State private var failed = false

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Image(systemName: "powerplug")
                    .foregroundStyle(Theme.accent)
                Text("Connect a machine")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(Theme.textPrimary)
            }
            Text("Connect a machine with a coding CLI installed. The connect command connects the machine to this server, starts the agent daemon, and shows the CLIs on its PATH here as agents.")
                .font(.footnote)
                .foregroundStyle(Theme.textSecondary)
            Text("1. Install the cotask CLI")
                .font(.footnote.weight(.semibold))
                .foregroundStyle(Theme.textPrimary)
            commandBlock(Self.installCommand)
            HStack(alignment: .firstTextBaseline) {
                Text("cotask tells you when a new version is out. Update with `cotask upgrade`, which runs brew upgrade and restarts the daemon.")
                    .font(.caption2)
                    .foregroundStyle(Theme.textSecondary)
                Spacer()
                Button(installCopied ? "Copied" : "Copy") {
                    UIPasteboard.general.string = Self.installCommand
                    installCopied = true
                }
                .font(.footnote.weight(.medium))
            }
            Text("2. Run the connect command on the machine")
                .font(.footnote.weight(.semibold))
                .foregroundStyle(Theme.textPrimary)
                .padding(.top, 4)
            if let command {
                commandBlock(command)
                HStack {
                    Button(copied ? "Copied" : "Copy") {
                        UIPasteboard.general.string = command
                        copied = true
                    }
                    .font(.footnote.weight(.medium))
                    Spacer()
                    Text("Works one time, in the next 15 minutes.")
                        .font(.caption2)
                        .foregroundStyle(Theme.textSecondary)
                }
            } else {
                Button {
                    _Concurrency.Task { await create() }
                } label: {
                    HStack(spacing: 6) {
                        if working { ProgressView().controlSize(.small) }
                        Image(systemName: "terminal")
                        Text("Get the connect command")
                    }
                    .font(.footnote.weight(.medium))
                }
                .disabled(working)
            }
            if failed {
                Text("The server did not make a connect command. Try again.")
                    .font(.caption)
                    .foregroundStyle(Theme.danger)
            }
        }
        .padding(.vertical, 6)
        .tint(Theme.accent)
    }

    private func commandBlock(_ text: String) -> some View {
        Text(text)
            .font(.caption.monospaced())
            .foregroundStyle(Theme.textPrimary)
            .textSelection(.enabled)
            .padding(10)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Theme.surface)
            .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
    }

    private func create() async {
        working = true
        failed = false
        defer { working = false }
        do {
            let code = try await APIClient.shared.connectCode()
            let text = "cotask connect \(serverAddress) --token \(code.code)"
            command = text
            UIPasteboard.general.string = text
            copied = true
        } catch {
            failed = true
        }
    }
}

/// One agent: what it is, what it did, and what a person can do with it.
struct AgentDetailView: View {
    let agentId: String
    let runtimes: [Runtime]
    let onChange: () async -> Void

    @State private var agent: Agent?
    @State private var jobs: [AgentJob] = []
    @State private var usage: AgentUsage?
    @State private var editing = false
    @State private var editingEnv = false
    @State private var errorMessage: String?
    @State private var busy = false

    private let api = APIClient.shared

    var body: some View {
        ZStack {
            Theme.groupedBackground.ignoresSafeArea()
            if let agent {
                content(agent)
            } else {
                ProgressView().tint(Theme.textSecondary)
            }
        }
        .navigationTitle(agent?.name ?? "Agent")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if let agent {
                ToolbarItem(placement: .primaryAction) {
                    Menu {
                        Button {
                            editing = true
                        } label: {
                            SwiftUI.Label("Edit", systemImage: "pencil")
                        }
                        Button {
                            editingEnv = true
                        } label: {
                            SwiftUI.Label("Environment variables", systemImage: "key")
                        }
                        if agent.runningTasks + agent.queuedTasks > 0 {
                            Button(role: .destructive) {
                                act { try await api.cancelAgentJobs(id: agent.id) }
                            } label: {
                                SwiftUI.Label("Cancel its jobs", systemImage: "stop.circle")
                            }
                        }
                        if agent.isArchived {
                            Button {
                                act { try await api.restoreAgent(id: agent.id) }
                            } label: {
                                SwiftUI.Label("Restore", systemImage: "arrow.uturn.backward")
                            }
                        } else {
                            Button(role: .destructive) {
                                act { try await api.archiveAgent(id: agent.id) }
                            } label: {
                                SwiftUI.Label("Archive", systemImage: "archivebox")
                            }
                        }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                    }
                    .disabled(busy)
                }
            }
        }
        .sheet(isPresented: $editing) {
            if let agent {
                AgentEditSheet(agent: agent, runtimes: runtimes) { input in
                    do {
                        self.agent = try await api.updateAgent(id: agent.id, input)
                        await onChange()
                        return nil
                    } catch {
                        return message(error)
                    }
                }
            }
        }
        .sheet(isPresented: $editingEnv) {
            if let agent {
                AgentEnvSheet(agent: agent) { updated in
                    self.agent = updated
                    await onChange()
                }
            }
        }
        .task { await load() }
        .refreshable { await load() }
    }

    private func content(_ agent: Agent) -> some View {
        List {
            if let errorMessage {
                ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
            }
            GroupSection {
                row("Status", agent.statusText)
                row("Provider", agent.provider)
                row("Machine", agent.runtimeName.isEmpty ? "—" : "\(agent.runtimeName) (\(agent.runtimeStatus))")
                row("Model", agent.model.isEmpty ? "Default" : agent.model)
                row("Parallel tasks", "\(agent.maxConcurrentTasks)")
                row("Who can bind it", agent.visibility == "team" ? "Owners and admins" : "Only its owner")
                if !agent.envKeys.isEmpty {
                    row("Environment", agent.envKeys.joined(separator: ", "))
                }
            }
            if !agent.description.isEmpty || !agent.instructions.isEmpty {
                GroupSection("Instructions") {
                    if !agent.description.isEmpty {
                        Text(agent.description).font(.footnote).foregroundStyle(Theme.textPrimary)
                    }
                    if !agent.instructions.isEmpty {
                        MarkdownText(content: agent.instructions)
                    }
                }
            }
            if let usage {
                GroupSection("Last \(usage.days) days") {
                    row("Turns", "\(usage.turns) (\(usage.completed) done, \(usage.failed) failed)")
                    row("Tokens in / out", "\(compactNumber(usage.inputTokens)) / \(compactNumber(usage.outputTokens))")
                    row("Cache read / write", "\(compactNumber(usage.cacheReadTokens)) / \(compactNumber(usage.cacheWriteTokens))")
                }
            }
            GroupSection("Activity") {
                if jobs.isEmpty {
                    Text("No turns yet.").font(.footnote).foregroundStyle(Theme.textSecondary)
                }
                ForEach(jobs) { job in
                    JobRow(job: job)
                }
            }
        }
        .groupedListStyle()
    }

    private func row(_ label: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline) {
            Text(label).foregroundStyle(Theme.textSecondary)
            Spacer(minLength: 12)
            Text(value).foregroundStyle(Theme.textPrimary).multilineTextAlignment(.trailing)
        }
        .font(.footnote)
    }

    private func load() async {
        do {
            async let agent = api.agent(id: agentId)
            async let jobs = api.agentJobs(id: agentId)
            async let usage = api.agentUsage(id: agentId)
            self.agent = try await agent
            self.jobs = (try? await jobs) ?? []
            self.usage = try? await usage
        } catch {
            errorMessage = message(error)
        }
    }

    private func act(_ block: @escaping () async throws -> Agent) {
        busy = true
        _Concurrency.Task {
            defer { busy = false }
            do {
                agent = try await block()
                await onChange()
                await load()
            } catch {
                errorMessage = message(error)
            }
        }
    }
}

private struct JobRow: View {
    let job: AgentJob
    @State private var showingWork = false

    var body: some View {
        Button {
            showingWork = true
        } label: {
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(job.status)
                        .font(.caption2.weight(.medium))
                        .foregroundStyle(color)
                    if !job.taskIdentifier.isEmpty {
                        Text(job.taskIdentifier)
                            .font(.caption.monospaced())
                            .foregroundStyle(Theme.textSecondary)
                    } else if job.chatSessionId != nil {
                        Text("Chat").font(.caption).foregroundStyle(Theme.textSecondary)
                    }
                    if !job.role.isEmpty {
                        Text(job.role).font(.caption).foregroundStyle(Theme.textSecondary)
                    }
                    Spacer(minLength: 4)
                    Text(TimeFormatting.short(job.createdAt))
                        .font(.caption2)
                        .foregroundStyle(Theme.textSecondary)
                }
                if !job.taskTitle.isEmpty {
                    Text(job.taskTitle)
                        .font(.footnote)
                        .foregroundStyle(Theme.textPrimary)
                        .lineLimit(1)
                }
                if !job.failureReason.isEmpty {
                    Text(job.failureReason)
                        .font(.caption)
                        .foregroundStyle(Theme.danger)
                        .lineLimit(2)
                }
            }
        }
        .buttonStyle(.plain)
        .sheet(isPresented: $showingWork) {
            TaskWorkSheet(jobId: job.id)
        }
    }

    private var color: Color {
        switch job.status {
        case "completed": return Theme.status(.done)
        case "failed": return Theme.danger
        case "running", "dispatched": return Theme.accent
        default: return Theme.textSecondary
        }
    }
}

/// Creates an agent on a machine, or edits one.
private struct AgentEditSheet: View {
    let agent: Agent?
    let runtimes: [Runtime]
    /// Saves; returns an error to show, or nil when it is saved.
    let onSave: (AgentInput) async -> String?

    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var description = ""
    @State private var instructions = ""
    @State private var runtimeId = ""
    @State private var model = ""
    @State private var maxConcurrent = 1
    @State private var teamVisible = false
    @State private var saving = false
    @State private var errorMessage: String?

    @FocusState private var focus: Field?

    private enum Field { case name, description, instructions }

    private var canSave: Bool {
        !saving && !name.trimmingCharacters(in: .whitespaces).isEmpty && (agent != nil || !runtimeId.isEmpty)
    }

    private var runtime: Runtime? { runtimes.first { $0.id == runtimeId } }

    var body: some View {
        ComposerSheet(
            submitIcon: agent == nil ? "arrow.up" : "checkmark",
            submitLabel: agent == nil ? "Create agent" : "Save",
            canSubmit: canSave,
            submitting: saving,
            onClose: { dismiss() },
            onSubmit: save
        ) {
            ComposerCapsule(text: agent == nil ? "New agent" : "Edit agent") {
                Image(systemName: "cpu").foregroundStyle(Theme.accent)
            }
        } content: {
            ComposerTitleField(prompt: "Agent name", text: $name) { focus = .description }
                .focused($focus, equals: .name)
            ComposerSubtitleField(prompt: "What the agent is for", text: $description)
                .focused($focus, equals: .description)
            Rectangle().fill(Theme.border).frame(height: 1).padding(.vertical, 2)
            ComposerBodyField(prompt: "Instructions for every turn…", text: $instructions, minLines: 8)
                .focused($focus, equals: .instructions)
            if let errorMessage {
                ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                    .padding(.horizontal, -16)
            }
        } bar: {
            PillBar {
                if agent == nil { machinePill }
                TextPill(
                    title: "Default model",
                    systemImage: "sparkles",
                    placeholder: "Model",
                    text: $model,
                    message: "Leave it empty to use the default model of the machine."
                )
                Menu {
                    ForEach(Array(Set([1, 2, 3, 4, 5, 8, 10, 20, maxConcurrent])).sorted(), id: \.self) { n in
                        Button { maxConcurrent = n } label: {
                            if n == maxConcurrent { SwiftUI.Label("\(n) at a time", systemImage: "checkmark") } else { Text("\(n) at a time") }
                        }
                    }
                } label: {
                    PropertyPill("\(maxConcurrent) at a time", systemImage: "square.stack.3d.up")
                }
                Menu {
                    Button { teamVisible = false } label: {
                        SwiftUI.Label("Only me", systemImage: teamVisible ? "lock" : "checkmark")
                    }
                    Button { teamVisible = true } label: {
                        SwiftUI.Label("Owners and admins can bind it", systemImage: teamVisible ? "checkmark" : "person.2")
                    }
                } label: {
                    PropertyPill(teamVisible ? "Team" : "Private", systemImage: teamVisible ? "person.2" : "lock")
                }
            }
        }
        .onAppear(perform: fill)
        .task {
            guard agent == nil else { return }
            try? await _Concurrency.Task.sleep(for: .milliseconds(400))
            if focus == nil { focus = .name }
        }
    }

    private var machinePill: some View {
        Menu {
            ForEach(runtimes) { r in
                Button { runtimeId = r.id } label: {
                    let text = "\(r.name.isEmpty ? r.daemonId : r.name) · \(r.provider)\(r.isOnline ? "" : " (offline)")"
                    if r.id == runtimeId { SwiftUI.Label(text, systemImage: "checkmark") } else { Text(text) }
                }
            }
        } label: {
            PropertyPill(text: runtime.map { $0.name.isEmpty ? $0.daemonId : $0.name } ?? "Machine", active: runtime != nil) {
                Circle()
                    .fill(runtime?.isOnline == true ? Theme.success : Theme.textSecondary.opacity(0.5))
                    .frame(width: 8, height: 8)
            }
        }
    }

    private func fill() {
        if let agent {
            name = agent.name
            description = agent.description
            instructions = agent.instructions
            model = agent.model
            maxConcurrent = max(1, agent.maxConcurrentTasks)
            teamVisible = agent.visibility == "team"
        } else if runtimeId.isEmpty {
            runtimeId = (runtimes.first { $0.isOnline } ?? runtimes.first)?.id ?? ""
        }
    }

    private func save() {
        saving = true
        errorMessage = nil
        let input = AgentInput(
            name: name.trimmingCharacters(in: .whitespacesAndNewlines),
            description: description,
            instructions: instructions,
            runtimeId: agent == nil ? runtimeId : nil,
            model: model.trimmingCharacters(in: .whitespacesAndNewlines),
            maxConcurrentTasks: maxConcurrent,
            visibility: teamVisible ? "team" : "private"
        )
        _Concurrency.Task {
            let error = await onSave(input)
            saving = false
            if let error {
                errorMessage = error
            } else {
                dismiss()
            }
        }
    }
}

// MARK: - Environment variables

private struct AgentEnvResponse: Decodable {
    let env: [String: String]?
}

extension APIClient {
    /// The only call that returns the values of the environment variables.
    func agentEnv(id: String) async throws -> [String: String] {
        try await send(.GET, "/agents/\(id)/env", as: AgentEnvResponse.self).env ?? [:]
    }

    func setAgentEnv(id: String, env: [String: String]) async throws -> Agent {
        try await send(.PUT, "/agents/\(id)/env", body: ["env": env], as: Agent.self)
    }
}

/// The environment variables of an agent, set for every turn of it, for
/// example a token for gh. The values are shown only here.
private struct AgentEnvSheet: View {
    let agent: Agent
    let onSaved: (Agent) async -> Void

    private struct Row: Identifiable {
        let id = UUID()
        var name: String
        var value: String
    }

    @Environment(\.dismiss) private var dismiss
    @State private var rows: [Row]?
    @State private var reveal = false
    @State private var busy = false
    @State private var errorMessage: String?

    private let api = APIClient.shared

    var body: some View {
        FormSheet(
            title: "Environment",
            canSubmit: rows != nil && !busy,
            submitting: busy,
            onClose: { dismiss() },
            onSubmit: save
        ) {
            if let errorMessage {
                GroupSection {
                    Text(errorMessage).font(.callout).foregroundStyle(.red)
                }
            }
            GroupSection {
                if let rows {
                    if rows.isEmpty {
                        Text("This agent has no variables.")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                    }
                    ForEach(Binding(get: { rows }, set: { self.rows = $0 })) { $row in
                        VStack(alignment: .leading, spacing: 6) {
                            TextField("NAME", text: $row.name)
                                .font(.callout.monospaced())
                                .textInputAutocapitalization(.characters)
                                .autocorrectionDisabled()
                            Group {
                                if reveal {
                                    TextField("value", text: $row.value)
                                } else {
                                    SecureField("value", text: $row.value)
                                }
                            }
                            .font(.callout.monospaced())
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                        }
                    }
                    .onDelete { self.rows?.remove(atOffsets: $0) }
                    Button {
                        self.rows?.append(Row(name: "", value: ""))
                    } label: {
                        SwiftUI.Label("Add variable", systemImage: "plus")
                    }
                } else {
                    ProgressView()
                }
            } footer: {
                Text("These variables are set for every turn of this agent, for example a token for gh. The values are stored on the server and are shown only here. Swipe a variable to remove it.")
            }
            GroupSection {
                Toggle("Show values", isOn: $reveal)
            }
        }
        .task { await load() }
    }

    private func load() async {
        guard rows == nil else { return }
        do {
            let env = try await api.agentEnv(id: agent.id)
            rows = env.keys.sorted().map { Row(name: $0, value: env[$0] ?? "") }
        } catch {
            errorMessage = message(error)
        }
    }

    private func save() {
        guard let rows else { return }
        var env: [String: String] = [:]
        for row in rows {
            let name = row.name.trimmingCharacters(in: .whitespaces)
            if !name.isEmpty { env[name] = row.value }
        }
        busy = true
        _Concurrency.Task {
            defer { busy = false }
            do {
                let updated = try await api.setAgentEnv(id: agent.id, env: env)
                await onSaved(updated)
                dismiss()
            } catch {
                errorMessage = message(error)
            }
        }
    }
}
