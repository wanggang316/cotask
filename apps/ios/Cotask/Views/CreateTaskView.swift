import SwiftUI

/// Sheet to create a new task. POSTs then the store refreshes the list.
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
    @State private var hasDueDate = false
    @State private var dueDate = Date()
    @State private var selectedLabelIds: Set<String> = []
    @State private var submitting = false
    /// The files of a new issue wait until the issue exists.
    @State private var files: [PickedFile] = []
    /// Set when the issue exists but a file failed; a retry uploads only the rest.
    @State private var created: Task?

    /// The parent of a new sub-task.
    private let parentId: String?

    init(projectId: String? = nil, parentId: String? = nil) {
        _projectId = State(initialValue: projectId)
        self.parentId = parentId
    }

    private var data: TaskStore { store.data }
    private var states: [ProjectState] { data.states(for: projectId) }

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                ScrollView {
                    VStack(alignment: .leading, spacing: 18) {
                        section("Title") {
                            TextField("", text: $title, prompt: Text("Issue title").foregroundColor(Theme.textSecondary.opacity(0.6)), axis: .vertical)
                                .foregroundStyle(Theme.textPrimary)
                                .padding(12)
                                .panel()
                        }

                        section("Description") {
                            VStack(alignment: .leading, spacing: 8) {
                                TextField("", text: $description, prompt: Text("Add details…").foregroundColor(Theme.textSecondary.opacity(0.6)), axis: .vertical)
                                    .lineLimit(3...8)
                                    .foregroundStyle(Theme.textPrimary)
                                    .disabled(created != nil)
                                HStack {
                                    attachMenu
                                    Spacer()
                                }
                                if !files.isEmpty {
                                    PendingFilesList(files: files, disabled: submitting) { file in
                                        files.removeAll { $0.id == file.id }
                                    }
                                }
                            }
                            .padding(12)
                            .panel()
                        }

                        section("Project") {
                            projectPicker
                        }

                        HStack(spacing: 12) {
                            if states.isEmpty { statusPicker } else { statePicker }
                            priorityPicker
                        }

                        if !data.users.isEmpty {
                            section("Assignee") {
                                assigneePicker
                            }
                        }

                        if !data.labels.isEmpty {
                            section("Labels") {
                                FlowLayout(spacing: 8) {
                                    ForEach(data.labels) { label in
                                        labelToggle(label)
                                    }
                                }
                            }
                        }

                        section("Due date") {
                            VStack(spacing: 8) {
                                Toggle(isOn: $hasDueDate) {
                                    Text("Set a due date").foregroundStyle(Theme.textPrimary)
                                }
                                .tint(Theme.accent)
                                if hasDueDate {
                                    DatePicker("", selection: $dueDate, displayedComponents: .date)
                                        .datePickerStyle(.graphical)
                                        .tint(Theme.accent)
                                }
                            }
                            .padding(12)
                            .panel()
                        }

                        if let error = data.errorMessage {
                            ErrorBanner(message: error) { data.errorMessage = nil }
                                .padding(.horizontal, -16)
                        }
                    }
                    .padding(16)
                }
            }
            .navigationTitle(parentId == nil ? "New issue" : "New sub-task")
            .task(id: projectId) {
                stateId = nil
                await data.loadStates(projectId: projectId)
            }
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
                        if submitting { ProgressView() } else { Text(created == nil ? "Create" : "Upload").bold() }
                    }
                    .disabled(title.trimmingCharacters(in: .whitespaces).isEmpty || submitting)
                }
            }
            .onAppear {
                // Default to the currently filtered project, if any.
                if projectId == nil, let pid = data.query.projectId {
                    projectId = pid
                }
            }
        }
        .presentationDragIndicator(.visible)
    }

    // MARK: - Files

    private var attachMenu: some View {
        AttachmentMenu(disabled: submitting) { picked in
            files.append(contentsOf: picked)
        } onError: { message in
            data.errorMessage = message
        } label: {
            HStack(spacing: 5) {
                Image(systemName: "paperclip")
                Text(files.isEmpty ? "Attach photos or files" : "Attach more")
            }
            .font(.subheadline)
            .foregroundStyle(Theme.textSecondary)
        }
        .accessibilityLabel("Attach files")
    }

    // MARK: - Sections

    @ViewBuilder
    private func section<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            FieldLabel(title)
            content()
        }
    }

    private var statusPicker: some View {
        VStack(alignment: .leading, spacing: 8) {
            FieldLabel("Status")
            Menu {
                ForEach(TaskStatus.allCases) { s in
                    Button { status = s } label: {
                        SwiftUI.Label(s.title, systemImage: s.symbolName)
                    }
                }
            } label: {
                HStack(spacing: 8) {
                    StatusIcon(status: status, size: 14)
                    Text(status.title).foregroundStyle(Theme.textPrimary)
                    Spacer()
                    Image(systemName: "chevron.up.chevron.down").font(.caption2).foregroundStyle(Theme.textSecondary)
                }
                .padding(12)
                .panel()
            }
        }
        .frame(maxWidth: .infinity)
    }

    /// The state of a task of a project with states.
    private var statePicker: some View {
        let current = states.state(stateId) ?? states.first
        return VStack(alignment: .leading, spacing: 8) {
            FieldLabel("State")
            Menu {
                ForEach(states) { s in
                    Button { stateId = s.id } label: {
                        SwiftUI.Label(s.name, systemImage: s.id == current?.id ? "checkmark" : s.category.symbolName)
                    }
                }
            } label: {
                HStack(spacing: 8) {
                    StatusIcon(status: current?.category ?? .backlog, size: 14)
                    Text(current?.name ?? "State").foregroundStyle(Theme.textPrimary).lineLimit(1)
                    Spacer()
                    Image(systemName: "chevron.up.chevron.down").font(.caption2).foregroundStyle(Theme.textSecondary)
                }
                .padding(12)
                .panel()
            }
        }
        .frame(maxWidth: .infinity)
    }

    private var assigneePicker: some View {
        Menu {
            Button { assigneeId = nil } label: {
                if assigneeId == nil { SwiftUI.Label("No assignee", systemImage: "checkmark") } else { Text("No assignee") }
            }
            Divider()
            ForEach(data.users) { user in
                Button { assigneeId = user.id } label: {
                    if assigneeId == user.id { SwiftUI.Label(user.name, systemImage: "checkmark") } else { Text(user.name) }
                }
            }
        } label: {
            HStack(spacing: 8) {
                Image(systemName: "person").foregroundStyle(Theme.textSecondary)
                Text(data.user(for: assigneeId)?.name ?? "No assignee")
                    .foregroundStyle(assigneeId == nil ? Theme.textSecondary : Theme.textPrimary)
                Spacer()
                Image(systemName: "chevron.up.chevron.down").font(.caption2).foregroundStyle(Theme.textSecondary)
            }
            .padding(12)
            .panel()
        }
    }

    private var priorityPicker: some View {
        VStack(alignment: .leading, spacing: 8) {
            FieldLabel("Priority")
            Menu {
                ForEach(Priority.allCases.reversed()) { p in
                    Button { priority = p } label: { Text(p.title) }
                }
            } label: {
                HStack(spacing: 8) {
                    PriorityIndicator(priority: priority)
                    Text(priority.title).foregroundStyle(Theme.textPrimary).lineLimit(1)
                    Spacer()
                    Image(systemName: "chevron.up.chevron.down").font(.caption2).foregroundStyle(Theme.textSecondary)
                }
                .padding(12)
                .panel()
            }
        }
        .frame(maxWidth: .infinity)
    }

    private var projectPicker: some View {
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
            HStack(spacing: 8) {
                if let p = data.project(for: projectId) {
                    ProjectDot(color: p.color)
                    Text(p.name).foregroundStyle(Theme.textPrimary)
                } else {
                    Image(systemName: "folder").foregroundStyle(Theme.textSecondary)
                    Text("No project").foregroundStyle(Theme.textSecondary)
                }
                Spacer()
                Image(systemName: "chevron.up.chevron.down").font(.caption2).foregroundStyle(Theme.textSecondary)
            }
            .padding(12)
            .panel()
        }
    }

    private func labelToggle(_ label: Label) -> some View {
        let selected = selectedLabelIds.contains(label.id)
        return Button {
            if selected { selectedLabelIds.remove(label.id) } else { selectedLabelIds.insert(label.id) }
        } label: {
            HStack(spacing: 5) {
                Circle().fill(Theme.custom(label.color)).frame(width: 7, height: 7)
                Text(label.name).font(.caption)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(selected ? Theme.accent.opacity(0.25) : Theme.panel)
            .foregroundStyle(selected ? Theme.textPrimary : Theme.textSecondary)
            .clipShape(Capsule())
            .overlay(Capsule().strokeBorder(selected ? Theme.accent : Theme.border))
        }
    }

    // MARK: - Submit

    private func submit() {
        submitting = true
        if let created {
            _Concurrency.Task { await uploadAndClose(created) }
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
            estimate: nil,
            dueDate: hasDueDate ? Self.dueDateFormatter.string(from: dueDate) : nil,
            labelIds: Array(selectedLabelIds)
        )
        _Concurrency.Task {
            guard let task = await data.createTask(req) else {
                submitting = false
                return
            }
            created = task
            await uploadAndClose(task)
        }
    }

    /// Uploads the files to the new issue and closes the sheet. When a file
    /// fails it keeps the sheet open, so a retry uploads the files left.
    private func uploadAndClose(_ task: Task) async {
        let ok = await data.uploadFiles(taskId: task.id, files: files) { file in
            files.removeAll { $0.id == file.id }
        }
        submitting = false
        if ok {
            dismiss()
        } else if let message = data.errorMessage {
            data.errorMessage = "\(task.identifier) is created, but \(message). Tap Upload to try the remaining files again."
        }
    }

    /// RFC3339 with fractional seconds, matching the backend's time format.
    private static let dueDateFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
}
