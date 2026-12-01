import SwiftUI

/// Sheet to create a new task, laid out like a note: a large title and a
/// description, the fields of the task as chips above the keyboard, and a
/// toolbar that attaches files and formats the description. POSTs, then
/// uploads the attached files, then the store refreshes the list.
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
    @State private var choosingDueDate = false
    @State private var selectedLabelIds: Set<String> = []
    @State private var submitting = false
    /// The files of a new issue wait until the issue exists.
    @State private var files: [PickedFile] = []
    /// Set when the issue exists but a file failed; a retry uploads only the rest.
    @State private var created: Task?
    @State private var attachSource: AttachmentSource?
    @FocusState private var focus: Field?

    private enum Field { case title, description }

    /// The parent of a new sub-task.
    private let parentId: String?

    init(projectId: String? = nil, parentId: String? = nil) {
        _projectId = State(initialValue: projectId)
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
                    TextField("", text: $title, prompt: Text("Issue title").foregroundColor(Theme.textSecondary.opacity(0.6)), axis: .vertical)
                        .font(.system(size: 26, weight: .semibold))
                        .foregroundStyle(Theme.textPrimary)
                        .focused($focus, equals: .title)
                        .disabled(created != nil)
                        .onChange(of: title) { _, value in
                            // A title is one line: return moves to the description.
                            guard value.contains("\n") else { return }
                            title = value.replacingOccurrences(of: "\n", with: "")
                            focus = .description
                        }
                    TextField("", text: $description, prompt: Text("Description…").foregroundColor(Theme.textSecondary.opacity(0.6)), axis: .vertical)
                        .font(.body)
                        .lineLimit(4...)
                        .foregroundStyle(Theme.textPrimary)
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
            stateId = nil
            await data.loadStates(projectId: projectId)
        }
        .task {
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
        HStack {
            Button {
                dismiss()
            } label: {
                Image(systemName: "xmark")
                    .font(.system(size: 17, weight: .semibold))
                    .foregroundStyle(Theme.textPrimary)
                    .frame(width: 44, height: 44)
                    .background(Theme.panel, in: Circle())
                    .overlay(Circle().strokeBorder(Theme.border))
            }
            .accessibilityLabel("Close")

            Spacer()
            projectMenu
            Spacer()

            Button {
                submit()
            } label: {
                Group {
                    if submitting {
                        ProgressView().tint(.white)
                    } else {
                        Image(systemName: "arrow.up")
                            .font(.system(size: 18, weight: .semibold))
                    }
                }
                .foregroundStyle(canSubmit || submitting ? Color.white : Theme.textSecondary.opacity(0.6))
                .frame(width: 44, height: 44)
                .background(canSubmit || submitting ? Theme.accent : Theme.panel, in: Circle())
                .overlay(Circle().strokeBorder(canSubmit || submitting ? Color.clear : Theme.border))
            }
            .disabled(!canSubmit)
            .accessibilityLabel(created == nil ? "Create issue" : "Upload files")
        }
        .padding(.horizontal, 16)
        .padding(.top, 16)
        .padding(.bottom, 12)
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
            HStack(spacing: 8) {
                if let p = data.project(for: projectId) {
                    ProjectDot(color: p.color, size: 12)
                    Text(p.key)
                        .foregroundStyle(Theme.textPrimary)
                } else {
                    Image(systemName: "folder")
                        .foregroundStyle(Theme.textSecondary)
                    Text("No project")
                        .foregroundStyle(Theme.textSecondary)
                }
            }
            .font(.system(size: 16, weight: .semibold))
            .lineLimit(1)
            .padding(.horizontal, 16)
            .frame(height: 44)
            .background(Theme.panel, in: Capsule())
            .overlay(Capsule().strokeBorder(Theme.border))
        }
        .disabled(created != nil)
    }

    // MARK: - Fields above the keyboard

    private var bottomBar: some View {
        VStack(spacing: 10) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    if states.isEmpty { statusChip } else { stateChip }
                    priorityChip
                    if !data.users.isEmpty { assigneeChip }
                    if !data.labels.isEmpty { labelsChip }
                    dueDateChip
                }
                .padding(.horizontal, 16)
            }
            .disabled(created != nil)
            toolbar
                .padding(.horizontal, 16)
        }
        .padding(.top, 8)
        .padding(.bottom, 8)
        .background(Theme.background)
    }

    private func chip<Icon: View>(_ text: String, active: Bool, @ViewBuilder icon: () -> Icon) -> some View {
        HStack(spacing: 6) {
            icon()
            Text(text).lineLimit(1)
        }
        .font(.system(size: 15, weight: .medium))
        .foregroundStyle(active ? Theme.textPrimary : Theme.textSecondary)
        .padding(.horizontal, 14)
        .frame(height: 38)
        .background(Theme.panel, in: Capsule())
        .overlay(Capsule().strokeBorder(Theme.border))
    }

    private var statusChip: some View {
        Menu {
            ForEach(TaskStatus.allCases) { s in
                Button { status = s } label: {
                    SwiftUI.Label(s.title, systemImage: s == status ? "checkmark" : s.symbolName)
                }
            }
        } label: {
            chip(status.title, active: true) { StatusIcon(status: status, size: 14) }
        }
    }

    /// The state of a task of a project with states.
    private var stateChip: some View {
        let current = states.state(stateId) ?? states.first
        return Menu {
            ForEach(states) { s in
                Button { stateId = s.id } label: {
                    SwiftUI.Label(s.name, systemImage: s.id == current?.id ? "checkmark" : s.category.symbolName)
                }
            }
        } label: {
            chip(current?.name ?? "State", active: true) {
                StatusIcon(status: current?.category ?? .backlog, size: 14)
            }
        }
    }

    private var priorityChip: some View {
        Menu {
            ForEach(Priority.allCases.reversed()) { p in
                Button { priority = p } label: {
                    if p == priority { SwiftUI.Label(p.title, systemImage: "checkmark") } else { Text(p.title) }
                }
            }
        } label: {
            chip(priority == .none ? "Priority" : priority.title, active: priority != .none) {
                PriorityIndicator(priority: priority)
            }
        }
    }

    private var assigneeChip: some View {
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
            if let user = data.user(for: assigneeId) {
                chip(user.name, active: true) { UserAvatar(name: user.name, avatarUrl: user.avatarUrl, size: 20) }
            } else {
                chip("Assignee", active: false) { Image(systemName: "person.crop.circle.dashed") }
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
            chip(text, active: !chosen.isEmpty) {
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
            chip(hasDueDate ? dueDate.formatted(.dateTime.month(.abbreviated).day()) : "Due date", active: hasDueDate) {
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
            data.errorMessage = "\(task.identifier) is created, but \(message). Tap the arrow to upload the remaining files again."
        }
    }

    /// RFC3339 with fractional seconds, matching the backend's time format.
    private static let dueDateFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
}
