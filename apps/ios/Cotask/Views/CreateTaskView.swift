import SwiftUI

/// Sheet to create a new task, laid out like a note: a large title and a
/// description, the fields of the task as chips above the keyboard, and a
/// toolbar that attaches files and formats the description. The store
/// refreshes the list after creation, before the files are uploaded.
struct CreateTaskView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var title = ""
    @State private var description = ""
    @State private var status: TaskStatus = .backlog
    /// A state of the chosen project; nil uses the status.
    @State private var stateId: String?
    @State private var priority: Priority = .none
    @State private var projectId: String?
    @State private var assigneeId: String?
    @State private var assigneeAgentId: String?
    @State private var closeOnMerge: Bool?
    @State private var userPickedState = false
    @State private var hasDueDate = false
    @State private var dueDate = Date()
    @State private var choosingDueDate = false
    @State private var selectedLabelIds: Set<String> = []
    @State private var submitting = false
    /// The files of a new issue wait until the issue exists.
    @State private var files: [PickedFile] = []
    /// Set when the issue exists but a file failed; a retry uploads only the rest.
    @State private var created: (task: Task, sessionID: UUID)?
    @State private var attachSource: AttachmentSource?
    @FocusState private var focus: Field?

    private enum Field { case title, description }

    /// The parent of a new sub-task.
    private let parentId: String?

    /// A status or a state set by the place the composer was opened from,
    /// such as the + of a status group.
    init(projectId: String? = nil, parentId: String? = nil,
         status: TaskStatus? = nil, stateId: String? = nil) {
        _projectId = State(initialValue: projectId)
        if let status { _status = State(initialValue: status) }
        _stateId = State(initialValue: stateId)
        self.parentId = parentId
    }

    private var data: TaskStore { store.data }
    private var states: [ProjectState] { data.states(for: projectId) }

    private var canSubmit: Bool {
        !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !submitting
    }

    var body: some View {
        VStack(spacing: 0) {
            header
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    if parentId != nil {
                        Text("New sub-task")
                            .font(.footnote.weight(.medium))
                            .foregroundStyle(Theme.textSecondary)
                    }
                    ComposerTitleField(prompt: "Issue title", text: $title) {
                        focus = .description
                    }
                    .focused($focus, equals: .title)
                    .disabled(created != nil)
                    ComposerBodyField(prompt: "Description…", text: $description)
                        .focused($focus, equals: .description)
                        .disabled(created != nil)
                    if !files.isEmpty {
                        PendingFilesList(files: files, disabled: submitting) { file in
                            files.removeAll { $0.id == file.id }
                        }
                        .padding(.top, 4)
                    }
                    if let error = data.errorMessage {
                        ErrorBanner(message: error) { data.errorMessage = nil }
                            .padding(.horizontal, -16)
                    }
                }
                .padding(.horizontal, 20)
                .padding(.top, 8)
                .padding(.bottom, 24)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .safeAreaInset(edge: .bottom) { bottomBar }
        .background(Theme.background.ignoresSafeArea())
        .attachmentPickers($attachSource, onPick: attach, onError: showError)
        .sheet(isPresented: $choosingDueDate) { dueDateSheet }
        .task(id: projectId) {
            await data.loadStates(projectId: projectId)
            // A state of another project does not apply.
            if let id = stateId, !states.contains(where: { $0.id == id }) { stateId = nil }
        }
        .task {
            await data.ensureAgentsLoaded()
            // The keyboard opens once the sheet is up.
            try? await _Concurrency.Task.sleep(for: .milliseconds(400))
            if focus == nil { focus = .title }
        }
        .onAppear {
            // Default to the currently filtered project, if any.
            if projectId == nil, parentId == nil, let pid = data.query.projectId {
                projectId = pid
            }
        }
        .presentationDragIndicator(.hidden)
        .presentationCornerRadius(28)
        .presentationBackground(Theme.background)
    }

    // MARK: - Header

    private var header: some View {
        ComposerHeader(
            submitLabel: created == nil ? "Create issue" : "Upload files",
            canSubmit: canSubmit,
            submitting: submitting,
            onClose: { dismiss() },
            onSubmit: submit
        ) {
            projectMenu
        }
    }

    private var projectMenu: some View {
        Menu {
            Button { projectId = nil } label: {
                if projectId == nil { SwiftUI.Label("No project", systemImage: "checkmark") } else { Text("No project") }
            }
            Divider()
            ForEach(data.projects.filter { !$0.isArchived }) { project in
                Button { projectId = project.id } label: {
                    if projectId == project.id {
                        SwiftUI.Label("\(project.key) · \(project.name)", systemImage: "checkmark")
                    } else {
                        Text("\(project.key) · \(project.name)")
                    }
                }
            }
        } label: {
            if let p = data.project(for: projectId) {
                ComposerCapsule(text: p.key) { ProjectDot(color: p.color, icon: p.icon, size: 12) }
            } else {
                ComposerCapsule(text: "No project", active: false) { Image(systemName: "folder") }
            }
        }
        .disabled(created != nil)
    }

    // MARK: - Fields above the keyboard

    private var bottomBar: some View {
        VStack(spacing: 10) {
            PillBar {
                if states.isEmpty { statusChip } else { stateChip }
                priorityChip
                if !data.users.isEmpty { assigneeChip }
                if data.agents.contains(where: { !$0.isArchived && $0.canBind }) || assigneeAgentId != nil { agentChip }
                closeOnMergeChip
                if !data.labels.isEmpty { labelsChip }
                dueDateChip
            }
            .disabled(created != nil)
            toolbar
                .padding(.horizontal, 16)
        }
        .padding(.top, 8)
        .padding(.bottom, 8)
        .background(Theme.background)
    }

    private var statusChip: some View {
        Menu {
            StatusMenuItems(selection: Binding(
                get: { status },
                set: {
                    userPickedState = true
                    status = $0
                }
            ))
        } label: {
            PropertyPill(text: status.title, active: true) { StatusIcon(status: status, size: 14) }
        }
    }

    /// The state of a task of a project with states.
    private var stateChip: some View {
        let current = states.state(stateId) ?? states.first
        return Menu {
            StateMenuItems(states: states, selection: Binding(
                get: { current?.id ?? "" },
                set: {
                    userPickedState = true
                    stateId = $0
                }
            ))
        } label: {
            PropertyPill(text: current?.name ?? "State", active: true) {
                StatusIcon(status: current?.category ?? .backlog, size: 14)
            }
        }
    }

    private var priorityChip: some View {
        Menu {
            PriorityMenuItems(selection: $priority)
        } label: {
            PropertyPill(text: priority == .none ? "Priority" : priority.title, active: priority != .none) {
                PriorityIndicator(priority: priority)
            }
        }
    }

    private var assigneeChip: some View {
        Menu {
            AssigneeMenuItems(users: data.users, selection: Binding(
                get: { assigneeId ?? "" },
                set: { assigneeId = $0.isEmpty ? nil : $0 }
            ))
        } label: {
            if let user = data.user(for: assigneeId) {
                PropertyPill(text: user.name, active: true) { UserAvatar(name: user.name, avatarUrl: user.avatarUrl, size: 20) }
            } else {
                PropertyPill(text: "Assignee", active: false) { Image(systemName: "person.crop.circle.dashed") }
            }
        }
    }

    private var agentChip: some View {
        let bindableAgents = data.agents.filter { !$0.isArchived && $0.canBind }
        return Menu {
            Button {
                assigneeAgentId = nil
            } label: {
                if assigneeAgentId == nil {
                    SwiftUI.Label("No agent", systemImage: "checkmark")
                } else {
                    Text("No agent")
                }
            }
            if !bindableAgents.isEmpty {
                Divider()
                ForEach(bindableAgents) { agent in
                    Button {
                        assigneeAgentId = agent.id
                        if !userPickedState && status == .backlog {
                            status = .todo
                            stateId = states.first(where: { $0.category == .todo })?.id
                        }
                    } label: {
                        if assigneeAgentId == agent.id {
                            SwiftUI.Label(agent.name, systemImage: "checkmark")
                        } else {
                            Text(agent.name)
                        }
                    }
                }
            }
        } label: {
            if let agent = data.agent(for: assigneeAgentId) {
                PropertyPill(text: agent.name, active: true) { Image(systemName: "cpu") }
            } else {
                PropertyPill(text: "Agent", active: false) { Image(systemName: "cpu") }
            }
        }
    }

    private var closeOnMergeChip: some View {
        let labelText: String = switch closeOnMerge {
        case .none: "PR merge: Inherit"
        case .some(true): "PR merge: Auto-close"
        case .some(false): "PR merge: Keep open"
        }
        return Menu {
            Button { closeOnMerge = nil } label: {
                if closeOnMerge == nil { SwiftUI.Label("Inherit", systemImage: "checkmark") } else { Text("Inherit") }
            }
            Button { closeOnMerge = true } label: {
                if closeOnMerge == true { SwiftUI.Label("Auto-close", systemImage: "checkmark") } else { Text("Auto-close") }
            }
            Button { closeOnMerge = false } label: {
                if closeOnMerge == false { SwiftUI.Label("Keep open", systemImage: "checkmark") } else { Text("Keep open") }
            }
        } label: {
            PropertyPill(text: labelText, active: closeOnMerge != nil) {
                Image(systemName: "arrow.triangle.merge")
            }
        }
    }

    private var labelsChip: some View {
        let chosen = data.labels.filter { selectedLabelIds.contains($0.id) }
        let text: String = switch chosen.count {
        case 0: "Labels"
        case 1: chosen[0].name
        default: "\(chosen.count) labels"
        }
        return Menu {
            ForEach(data.labels) { label in
                Button {
                    if selectedLabelIds.contains(label.id) {
                        selectedLabelIds.remove(label.id)
                    } else {
                        selectedLabelIds.insert(label.id)
                    }
                } label: {
                    if selectedLabelIds.contains(label.id) {
                        SwiftUI.Label(label.name, systemImage: "checkmark")
                    } else {
                        Text(label.name)
                    }
                }
            }
        } label: {
            PropertyPill(text: text, active: !chosen.isEmpty) {
                if chosen.isEmpty {
                    Image(systemName: "tag")
                } else {
                    HStack(spacing: -3) {
                        ForEach(chosen.prefix(3)) { label in
                            Circle()
                                .fill(Theme.custom(label.color))
                                .frame(width: 9, height: 9)
                                .overlay(Circle().strokeBorder(Theme.panel, lineWidth: 1))
                        }
                    }
                }
            }
        }
    }

    private var dueDateChip: some View {
        Button {
            choosingDueDate = true
        } label: {
            PropertyPill(text: hasDueDate ? dueDate.formatted(.dateTime.month(.abbreviated).day()) : "Due date", active: hasDueDate) {
                Image(systemName: "calendar")
            }
        }
    }

    private var dueDateSheet: some View {
        NavigationStack {
            DatePicker("", selection: $dueDate, displayedComponents: .date)
                .datePickerStyle(.graphical)
                .tint(Theme.accent)
                .padding(.horizontal, 16)
                .onChange(of: dueDate) { _, _ in hasDueDate = true }
                .navigationTitle("Due date")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button("Clear") {
                            hasDueDate = false
                            choosingDueDate = false
                        }
                    }
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Done") {
                            hasDueDate = true
                            choosingDueDate = false
                        }
                        .bold()
                    }
                }
        }
        .presentationDetents([.medium, .large])
    }

    // MARK: - Toolbar

    private var toolbar: some View {
        HStack(spacing: 0) {
            AttachmentMenu(disabled: submitting, onPick: attach, onError: showError) {
                toolIcon("paperclip")
            }
            .accessibilityLabel("Attach files")

            Rectangle()
                .fill(Theme.border)
                .frame(width: 1, height: 22)

            toolButton("photo", label: "Add photos") { attachSource = .photos }
            if AttachmentSource.hasCamera {
                toolButton("camera", label: "Take photo") { attachSource = .camera }
            }
            if !data.users.isEmpty {
                Menu {
                    ForEach(data.users) { user in
                        Button(user.name) { mention(user) }
                    }
                } label: {
                    toolIcon("at")
                }
                .accessibilityLabel("Mention someone")
            }
            toolButton("list.bullet", label: "Bulleted list") { insertLine("- ") }
            toolButton("checklist", label: "Checklist") { insertLine("- [ ] ") }
            toolButton("text.quote", label: "Quote") { insertLine("> ") }
        }
        .padding(.horizontal, 6)
        .frame(height: 50)
        .background(Theme.panel, in: Capsule())
        .overlay(Capsule().strokeBorder(Theme.border))
        .disabled(submitting)
    }

    private func toolIcon(_ systemName: String) -> some View {
        Image(systemName: systemName)
            .font(.system(size: 18, weight: .medium))
            .foregroundStyle(Theme.textPrimary)
            .frame(maxWidth: .infinity, minHeight: 44)
            .contentShape(Rectangle())
    }

    private func toolButton(_ systemName: String, label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) { toolIcon(systemName) }
            .accessibilityLabel(label)
    }

    /// Starts a new line of the description with `prefix`, such as a list item.
    private func insertLine(_ prefix: String) {
        if !description.isEmpty && !description.hasSuffix("\n") { description += "\n" }
        description += prefix
        focus = .description
    }

    private func mention(_ user: User) {
        if !description.isEmpty && !description.hasSuffix(" ") && !description.hasSuffix("\n") { description += " " }
        description += "@\(user.name) "
        focus = .description
    }

    // MARK: - Files

    private func attach(_ picked: [PickedFile]) {
        files.append(contentsOf: picked)
    }

    private func showError(_ message: String) {
        data.errorMessage = message
    }

    // MARK: - Submit

    private func submit() {
        guard canSubmit else { return }
        submitting = true
        if let created {
            _Concurrency.Task { await uploadAndClose(created.task, sessionID: created.sessionID) }
            return
        }
        let req = TaskCreateRequest(
            title: title.trimmingCharacters(in: .whitespacesAndNewlines),
            description: description,
            status: status.rawValue,
            stateId: states.isEmpty ? nil : (states.state(stateId) ?? states.first)?.id,
            priority: priority.rawValue,
            projectId: projectId,
            parentId: parentId,
            assigneeId: assigneeId,
            assigneeAgentId: assigneeAgentId,
            closeOnMerge: closeOnMerge,
            estimate: nil,
            dueDate: hasDueDate ? Self.dueDateFormatter.string(from: dueDate) : nil,
            labelIds: Array(selectedLabelIds)
        )
        let sessionID = store.api.sessionID
        _Concurrency.Task {
            guard let task = await data.createTask(req, sessionID: sessionID) else {
                submitting = false
                return
            }
            created = (task, sessionID)
            await uploadAndClose(task, sessionID: sessionID)
        }
    }

    /// Uploads the files to the new issue and closes the sheet. When a file
    /// fails it keeps the sheet open, so a retry uploads the files left.
    private func uploadAndClose(_ task: Task, sessionID: UUID) async {
        let result = await data.uploadFiles(taskId: task.id, files: files, sessionID: sessionID) { file in
            files.removeAll { $0.id == file.id }
        }
        submitting = false
        guard store.api.sessionID == sessionID else { return }
        switch result {
        case .uploaded:
            dismiss()
        case .failed(let message):
            data.errorMessage = "\(task.identifier) is created, but \(message). Tap the arrow to upload the remaining files again."
        case .cancelled, .unauthorized:
            return
        }
    }

    /// RFC3339 with fractional seconds, matching the backend's time format.
    private static let dueDateFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
}
