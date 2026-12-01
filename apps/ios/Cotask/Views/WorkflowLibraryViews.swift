import SwiftUI

// The workflow library: the older way a project runs its tasks, where a
// workflow starts when an issue enters one of its states. The web shows it
// under "Advanced" for a project that still enables workflows, and so does
// the app.

extension JSONValue: Encodable {
    func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .string(let s): try c.encode(s)
        case .number(let n):
            // Whole numbers go back as integers, which the server reads as such.
            if n == n.rounded(), abs(n) < 1e15 { try c.encode(Int64(n)) } else { try c.encode(n) }
        case .bool(let b): try c.encode(b)
        case .array(let list): try c.encode(list)
        case .object(let dict): try c.encode(dict)
        case .null: try c.encodeNil()
        }
    }

    var object: [String: JSONValue] {
        if case .object(let dict) = self { return dict }
        return [:]
    }

    var list: [JSONValue] {
        if case .array(let list) = self { return list }
        return []
    }
}

/// A workflow of the team's library, at its latest version.
struct LibraryWorkflow: Decodable, Hashable, Identifiable {
    let id: String
    let slug: String
    let name: String
    let version: Int
    /// The definition, kept whole so that a change of a prompt sends back
    /// every other field as it was.
    let definition: JSONValue

    var def: [String: JSONValue] { definition.object }
    var summary: String {
        let d = def.str("description")
        return d.isEmpty ? name : d
    }
    var onStates: [String] { def["on"]?.object.strings("states") ?? [] }
    var roles: [String] { def["roles"]?.object.keys.sorted() ?? [] }
    var inputs: [WorkflowInputSpec] {
        let all = def["inputs"]?.object ?? [:]
        return all.keys.sorted().map { WorkflowInputSpec(name: $0, spec: all[$0]?.object ?? [:]) }
    }
    var prompts: [String: String] { (def["prompts"]?.object ?? [:]).mapValues(\.string) }
    var steps: [JSONValue] { def["steps"]?.list ?? [] }

    /// The definition with one prompt changed.
    func definition(settingPrompt ref: String, to text: String) -> JSONValue {
        var d = def
        var prompts = d["prompts"]?.object ?? [:]
        prompts[ref] = .string(text)
        d["prompts"] = .object(prompts)
        return .object(d)
    }
}

/// One input of a workflow and its type, default and bounds.
struct WorkflowInputSpec: Identifiable {
    let name: String
    let spec: [String: JSONValue]
    var id: String { name }
}

/// A workflow enabled in a project, with the agents of its roles and the
/// values of its inputs.
struct ProjectWorkflowBinding: Decodable, Hashable {
    let projectId: String
    let workflowId: String
    let slug: String
    let position: Int
    let roleAgents: [String: String]
    let inputs: [String: JSONValue]

    enum CodingKeys: String, CodingKey { case projectId, workflowId, slug, position, roleAgents, inputs }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        projectId = try c.decode(String.self, forKey: .projectId)
        workflowId = try c.decode(String.self, forKey: .workflowId)
        slug = (try? c.decode(String.self, forKey: .slug)) ?? ""
        position = (try? c.decode(Int.self, forKey: .position)) ?? 0
        roleAgents = ((try? c.decodeIfPresent([String: String].self, forKey: .roleAgents)) ?? nil) ?? [:]
        inputs = ((try? c.decodeIfPresent([String: JSONValue].self, forKey: .inputs)) ?? nil) ?? [:]
    }
}

private struct ProjectWorkflowInput: Encodable {
    let roleAgents: [String: String]
    let inputs: [String: JSONValue]
}

private struct WorkflowDefinitionInput: Encodable {
    let definition: JSONValue
}

extension APIClient {
    func workflows() async throws -> [LibraryWorkflow] {
        try await send(.GET, "/workflows", as: [LibraryWorkflow].self)
    }

    func projectWorkflows(projectId: String) async throws -> [ProjectWorkflowBinding] {
        try await send(.GET, "/projects/\(projectId)/workflows", as: [ProjectWorkflowBinding].self)
    }

    /// Enables a workflow in the project, or updates its bindings.
    func setProjectWorkflow(
        projectId: String, workflowId: String, roleAgents: [String: String], inputs: [String: JSONValue]
    ) async throws -> [ProjectWorkflowBinding] {
        try await send(
            .POST, "/projects/\(projectId)/workflows/\(workflowId)",
            body: ProjectWorkflowInput(roleAgents: roleAgents, inputs: inputs),
            as: [ProjectWorkflowBinding].self
        )
    }

    func removeProjectWorkflow(projectId: String, workflowId: String) async throws {
        try await sendNoContent(.DELETE, "/projects/\(projectId)/workflows/\(workflowId)")
    }

    /// Adds a version to a workflow when the definition changed.
    func saveWorkflowDefinition(id: String, definition: JSONValue) async throws -> LibraryWorkflow {
        try await send(.POST, "/workflows/\(id)", body: WorkflowDefinitionInput(definition: definition), as: LibraryWorkflow.self)
    }
}

// MARK: - Section of the workflow page

/// The workflow library of a project, shown only while the project enables
/// a workflow of it.
struct WorkflowLibrarySection: View {
    let projectId: String
    let agents: [Agent]
    let readOnly: Bool

    @State private var workflows: [LibraryWorkflow] = []
    @State private var bindings: [ProjectWorkflowBinding] = []

    private let api = APIClient.shared

    private var enabledIds: Set<String> { Set(bindings.map(\.workflowId)) }

    var body: some View {
        Group {
            if !bindings.isEmpty {
                Section {
                    ForEach(sorted) { workflow in
                        NavigationLink {
                            WorkflowLibraryDetail(
                                projectId: projectId, workflow: workflow,
                                binding: bindings.first { $0.workflowId == workflow.id },
                                agents: agents, readOnly: readOnly
                            ) { await load() }
                            .hidesTabBar()
                        } label: {
                            row(workflow)
                        }
                    }
                } header: {
                    Text("Advanced: workflow library")
                } footer: {
                    Text("A workflow starts when an issue enters its state. A state with no workflow waits for you.")
                }
                .listRowBackground(Theme.panel)
            }
        }
        .task { await load() }
    }

    /// The enabled workflows first, in their order, then the rest of the library.
    private var sorted: [LibraryWorkflow] {
        let position = Dictionary(bindings.map { ($0.workflowId, $0.position) }, uniquingKeysWith: { a, _ in a })
        return workflows.sorted {
            switch (position[$0.id], position[$1.id]) {
            case let (a?, b?): return a < b
            case (.some, nil): return true
            case (nil, .some): return false
            default: return $0.slug < $1.slug
            }
        }
    }

    private func row(_ workflow: LibraryWorkflow) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                Text(workflow.slug)
                    .font(.callout.monospaced())
                    .foregroundStyle(Theme.textPrimary)
                if enabledIds.contains(workflow.id) {
                    Text("Enabled")
                        .font(.caption2.weight(.medium))
                        .foregroundStyle(Theme.accent)
                }
            }
            Text("on \(workflow.onStates.joined(separator: ", "))")
                .font(.caption)
                .foregroundStyle(Theme.textSecondary)
        }
    }

    private func load() async {
        async let w = api.workflows()
        async let b = api.projectWorkflows(projectId: projectId)
        bindings = (try? await b) ?? []
        workflows = (try? await w) ?? []
    }
}

// MARK: - One workflow

struct WorkflowLibraryDetail: View {
    let projectId: String
    let agents: [Agent]
    let readOnly: Bool
    let onChange: () async -> Void

    @State private var workflow: LibraryWorkflow
    @State private var binding: ProjectWorkflowBinding?
    @State private var inputDrafts: [String: String] = [:]
    @State private var busy = false
    @State private var errorMessage: String?

    private let api = APIClient.shared

    init(
        projectId: String, workflow: LibraryWorkflow, binding: ProjectWorkflowBinding?,
        agents: [Agent], readOnly: Bool, onChange: @escaping () async -> Void
    ) {
        self.projectId = projectId
        self.agents = agents
        self.readOnly = readOnly
        self.onChange = onChange
        _workflow = State(initialValue: workflow)
        _binding = State(initialValue: binding)
    }

    private var roleAgents: [String: String] { binding?.roleAgents ?? [:] }
    private var inputValues: [String: JSONValue] { binding?.inputs ?? [:] }

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()
            List {
                if let errorMessage {
                    ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                }
                Section {
                    Text(workflow.summary)
                        .font(.footnote)
                        .foregroundStyle(Theme.textPrimary)
                    LabeledContent("Version", value: "v\(workflow.version)")
                    LabeledContent("Starts in", value: workflow.onStates.joined(separator: ", "))
                    if !readOnly {
                        if binding != nil {
                            Button("Disable in this project", role: .destructive) { disable() }
                        } else {
                            Button("Enable in this project") { save(roleAgents: [:], inputs: [:]) }
                        }
                    }
                } header: {
                    Text(binding != nil ? "Enabled in this project" : "Not enabled")
                }
                .listRowBackground(Theme.panel)

                if !workflow.roles.isEmpty { rolesSection }
                if !workflow.inputs.isEmpty { inputsSection }
                if !workflow.prompts.isEmpty { promptsSection }
                stepsSection
            }
            .scrollContentBackground(.hidden)
            .disabled(busy)
        }
        .navigationTitle(workflow.slug)
        .navigationBarTitleDisplayMode(.inline)
        .toolbarBackground(Theme.surface, for: .navigationBar)
        .toolbarBackground(.visible, for: .navigationBar)
    }

    private var rolesSection: some View {
        Section {
            ForEach(workflow.roles, id: \.self) { role in
                Picker(selection: Binding(
                    get: { roleAgents[role] ?? "" },
                    set: { value in
                        var next = roleAgents
                        next[role] = value
                        save(roleAgents: next, inputs: inputValues)
                    }
                )) {
                    Text("No agent").tag("")
                    ForEach(bindable(roleAgents[role])) { agent in
                        Text(agent.label).tag(agent.id)
                    }
                } label: {
                    Text(role).foregroundStyle(RoleColor.color(role))
                }
                .disabled(binding == nil || readOnly)
            }
        } header: {
            Text("Roles")
        }
        .listRowBackground(Theme.panel)
    }

    private var inputsSection: some View {
        Section {
            ForEach(workflow.inputs) { input in
                let number = input.spec.str("type") == "number"
                HStack {
                    Text(input.name)
                        .font(.footnote.monospaced())
                        .foregroundStyle(Theme.textSecondary)
                    Spacer(minLength: 12)
                    TextField("value", text: Binding(
                        get: { inputDrafts[input.name] ?? (inputValues[input.name] ?? input.spec["default"] ?? .null).text },
                        set: { inputDrafts[input.name] = $0 }
                    ))
                    .multilineTextAlignment(.trailing)
                    .keyboardType(number ? .decimalPad : .default)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .frame(maxWidth: 160)
                }
                .disabled(binding == nil || readOnly)
            }
            if !inputDrafts.isEmpty, binding != nil, !readOnly {
                Button("Save inputs") { saveInputs() }
            }
        } header: {
            Text("Inputs")
        }
        .listRowBackground(Theme.panel)
    }

    private var promptsSection: some View {
        Section {
            ForEach(workflow.prompts.keys.sorted(), id: \.self) { ref in
                NavigationLink {
                    WorkflowPromptEditor(
                        ref: ref, text: workflow.prompts[ref] ?? "", version: workflow.version, readOnly: readOnly
                    ) { text in
                        do {
                            workflow = try await api.saveWorkflowDefinition(
                                id: workflow.id, definition: workflow.definition(settingPrompt: ref, to: text)
                            )
                            await onChange()
                            return nil
                        } catch {
                            return message(error)
                        }
                    }
                    .hidesTabBar()
                } label: {
                    Text(ref.hasPrefix("prompts/") ? String(ref.dropFirst("prompts/".count)) : ref)
                        .font(.footnote.monospaced())
                        .foregroundStyle(Theme.textPrimary)
                }
            }
        } header: {
            Text("Prompts")
        }
        .listRowBackground(Theme.panel)
    }

    private var stepsSection: some View {
        Section {
            ForEach(flatten(workflow.steps, depth: 0)) { item in
                StepLine(step: item.step, depth: item.depth)
            }
        } header: {
            Text("Steps")
        }
        .listRowBackground(Theme.panel)
    }

    private struct FlatStep: Identifiable {
        let id: String
        let step: [String: JSONValue]
        let depth: Int
    }

    private func flatten(_ steps: [JSONValue], depth: Int, path: String = "") -> [FlatStep] {
        var out: [FlatStep] = []
        for (index, value) in steps.enumerated() {
            let step = value.object
            let key = "\(path)/\(index)"
            out.append(FlatStep(id: key, step: step, depth: depth))
            out += flatten(step["steps"]?.list ?? [], depth: depth + 1, path: key)
        }
        return out
    }

    private func bindable(_ current: String?) -> [Agent] {
        agents.filter { !$0.isArchived && ($0.canBind || $0.id == current) }
    }

    // MARK: Acting

    private func save(roleAgents: [String: String], inputs: [String: JSONValue]) {
        run {
            let list = try await api.setProjectWorkflow(
                projectId: projectId, workflowId: workflow.id, roleAgents: roleAgents, inputs: inputs
            )
            binding = list.first { $0.workflowId == workflow.id }
        }
    }

    private func saveInputs() {
        var next = inputValues
        for (name, raw) in inputDrafts {
            let spec = workflow.inputs.first { $0.name == name }?.spec ?? [:]
            if spec.str("type") == "number" {
                guard let n = Double(raw.trimmingCharacters(in: .whitespaces)) else {
                    errorMessage = "\(name) needs a number."
                    return
                }
                next[name] = .number(n)
            } else {
                next[name] = .string(raw)
            }
        }
        inputDrafts = [:]
        save(roleAgents: roleAgents, inputs: next)
    }

    private func disable() {
        run {
            try await api.removeProjectWorkflow(projectId: projectId, workflowId: workflow.id)
            binding = nil
        }
    }

    private func run(_ block: @escaping () async throws -> Void) {
        busy = true
        _Concurrency.Task {
            defer { busy = false }
            do {
                try await block()
                await onChange()
            } catch {
                errorMessage = message(error)
            }
        }
    }
}

/// One step of a workflow, in words, indented by its depth.
private struct StepLine: View {
    let step: [String: JSONValue]
    let depth: Int

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(step.str("kind"))
                .font(.caption.monospaced())
                .foregroundStyle(Theme.textSecondary)
                .frame(width: 76, alignment: .leading)
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .font(.footnote)
                    .foregroundStyle(Theme.textPrimary)
                if !step.str("role").isEmpty {
                    Text(step.str("role"))
                        .font(.caption)
                        .foregroundStyle(RoleColor.color(step.str("role")))
                }
                if !step.str("if").isEmpty {
                    Text("if \(step.str("if"))")
                        .font(.caption.monospaced())
                        .foregroundStyle(Theme.textSecondary)
                }
            }
        }
        .padding(.leading, CGFloat(depth) * 14)
    }

    private var title: String {
        for key in ["name", "state", "text", "run", "until", "while", "close", "id"] where !step.str(key).isEmpty {
            return step.str(key)
        }
        return step.str("kind")
    }
}

/// Changes one prompt of a workflow; saving adds a version.
private struct WorkflowPromptEditor: View {
    let ref: String
    let version: Int
    let readOnly: Bool
    /// Returns the error, or nil when the version was saved.
    let onSave: (String) async -> String?

    @Environment(\.dismiss) private var dismiss
    @State private var original: String
    @State private var text: String
    @State private var busy = false
    @State private var errorMessage: String?

    init(ref: String, text: String, version: Int, readOnly: Bool, onSave: @escaping (String) async -> String?) {
        self.ref = ref
        self.version = version
        self.readOnly = readOnly
        self.onSave = onSave
        _original = State(initialValue: text)
        _text = State(initialValue: text)
    }

    var body: some View {
        VStack(spacing: 0) {
            if let errorMessage {
                ErrorBanner(message: errorMessage) { self.errorMessage = nil }
            }
            TextEditor(text: $text)
                .font(.footnote.monospaced())
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .scrollContentBackground(.hidden)
                .padding(8)
                .disabled(readOnly)
        }
        .background(Theme.background.ignoresSafeArea())
        .navigationTitle(ref)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if !readOnly {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save as v\(version + 1)") {
                        busy = true
                        _Concurrency.Task {
                            errorMessage = await onSave(text)
                            busy = false
                            if errorMessage == nil { dismiss() }
                        }
                    }
                    .disabled(busy || text == original)
                }
            }
        }
    }
}
