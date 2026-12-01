import SwiftUI
import QuickLook

/// Task detail: shows all fields and allows editing status, priority, done,
/// title/description, plus delete. Every change PATCHes the server.
struct TaskDetailView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    let taskId: String

    @State private var editingText = false
    @State private var draftTitle = ""
    @State private var draftDescription = ""
    @State private var showDeleteConfirm = false
    @State private var subTasks: [Task] = []
    @State private var parent: Task?
    @State private var creatingSubTask = false
    @State private var files: [Attachment] = []
    @State private var previewURL: URL?
    @State private var gallery: ImageGallery?

    private var data: TaskStore { store.data }
    private var task: Task? { data.tasks.first { $0.id == taskId } }

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()
            if let task {
                content(task)
            } else {
                EmptyStateView(icon: "questionmark.circle", title: "Issue not found", message: "It may have been deleted.")
            }
        }
        .navigationTitle(task?.identifier ?? "Issue")
        .navigationBarTitleDisplayMode(.inline)
        .toolbarBackground(Theme.surface, for: .navigationBar)
        .toolbarBackground(.visible, for: .navigationBar)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                if let task {
                    Menu {
                        Button {
                            beginEdit(task)
                        } label: { SwiftUI.Label("Edit title & description", systemImage: "pencil") }
                        Button(role: .destructive) {
                            showDeleteConfirm = true
                        } label: { SwiftUI.Label("Delete issue", systemImage: "trash") }
                    } label: {
                        Image(systemName: "ellipsis.circle")
                    }
                }
            }
        }
        .confirmationDialog("Delete this issue?", isPresented: $showDeleteConfirm, titleVisibility: .visible) {
            Button("Delete", role: .destructive) {
                guard let task else { return }
                _Concurrency.Task {
                    if await data.deleteTask(task) { dismiss() }
                }
            }
            Button("Cancel", role: .cancel) {}
        }
        .sheet(isPresented: $editingText) {
            editSheet
        }
        .sheet(isPresented: $creatingSubTask, onDismiss: {
            _Concurrency.Task { await loadRelations() }
        }) {
            if let task {
                CreateTaskView(projectId: task.projectId, parentId: task.id)
            }
        }
        .task { await loadRelations() }
        .quickLookPreview($previewURL)
        .fullScreenCover(item: $gallery) { gallery in
            ImageViewer(sources: gallery.sources, start: gallery.start)
        }
    }

    /// Reads the states of the project, the sub-tasks and the parent.
    private func loadRelations() async {
        guard let task else { return }
        await data.loadStates(projectId: task.projectId)
        subTasks = await data.subTasks(of: task.id)
        files = await data.attachments(of: task.id)
        if let parentId = task.parentId {
            parent = await data.fetchTask(id: parentId)
        }
    }

    @ViewBuilder
    private func content(_ task: Task) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                // Title + done toggle
                HStack(alignment: .top, spacing: 12) {
                    Button {
                        _Concurrency.Task { await data.toggleDone(task) }
                    } label: {
                        StatusIcon(status: task.status, size: 24)
                    }
                    Text(task.title)
                        .font(.title3.weight(.semibold))
                        .foregroundStyle(Theme.textPrimary)
                        .strikethrough(task.status == .canceled)
                    Spacer(minLength: 0)
                }

                if let parent {
                    NavigationLink(value: RoomRoute(taskId: parent.id)) {
                        HStack(spacing: 4) {
                            Image(systemName: "arrow.turn.left.up")
                            Text("Sub-task of")
                            Text(parent.identifier).font(.caption.monospaced())
                                .foregroundStyle(Theme.textPrimary)
                            Text(parent.title).lineLimit(1)
                        }
                        .font(.caption)
                        .foregroundStyle(Theme.textSecondary)
                    }
                    .buttonStyle(.plain)
                }

                roomLink(task)

                if !task.description.isEmpty {
                    MarkdownText(content: task.description, style: .body)
                } else {
                    Text("No description")
                        .font(.body)
                        .foregroundStyle(Theme.textSecondary.opacity(0.6))
                }

                if !files.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        Text("Attachments")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(Theme.textSecondary)
                        AttachmentList(files: files, onOpen: open)
                    }
                }

                Divider().overlay(Theme.border)

                // Property rows
                VStack(spacing: 0) {
                    if data.states(for: task.projectId).isEmpty {
                        statusRow(task)
                    } else {
                        stateRow(task)
                    }
                    propertyDivider
                    priorityRow(task)
                    propertyDivider
                    assigneeRow(task)
                    propertyDivider
                    projectRow(task)
                    if let due = task.dueDateDisplay {
                        propertyDivider
                        propertyRow(icon: "calendar", label: "Due", value: due)
                    }
                    if let estimate = task.estimate {
                        propertyDivider
                        propertyRow(icon: "gauge", label: "Estimate", value: "\(estimate)")
                    }
                    propertyDivider
                    propertyRow(icon: "number", label: "Number", value: "#\(task.number)")
                    propertyDivider
                    propertyRow(icon: "clock", label: "Created", value: task.createdAtDisplay)
                    propertyDivider
                    propertyRow(icon: "clock.arrow.circlepath", label: "Updated", value: task.updatedAtDisplay)
                }
                .panel()

                subTaskSection(task)

                if !task.labels.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        Text("Labels")
                            .font(.caption.weight(.medium))
                            .foregroundStyle(Theme.textSecondary)
                        FlowLayout(spacing: 6) {
                            ForEach(task.labels) { LabelChip(label: $0) }
                        }
                    }
                }

                if let error = data.errorMessage {
                    ErrorBanner(message: error) { data.errorMessage = nil }
                        .padding(.horizontal, -16)
                }
            }
            .padding(16)
        }
    }

    // MARK: - Files

    /// An image opens full screen with the other images; another file opens
    /// in Quick Look.
    private func open(_ file: Attachment) {
        if file.isImage {
            gallery = ImageGallery(files: files, start: file)
            return
        }
        _Concurrency.Task {
            do {
                previewURL = try await AttachmentFiles.localURL(for: file)
            } catch {
                data.errorMessage = "Could not open \(file.name)."
            }
        }
    }

    // MARK: - Room

    /// The way into the room, where agents and people work on the task.
    private func roomLink(_ task: Task) -> some View {
        NavigationLink(value: RoomRoute(taskId: task.id)) {
            HStack(spacing: 10) {
                Image(systemName: "bubble.left.and.bubble.right")
                    .foregroundStyle(Theme.accent)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Room")
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(Theme.textPrimary)
                    if !task.roomDetail.isEmpty {
                        Text(task.roomDetail)
                            .font(.caption)
                            .foregroundStyle(Theme.textSecondary)
                            .lineLimit(1)
                    }
                }
                Spacer(minLength: 4)
                RoomStatusChip(status: task.roomStatus)
                Image(systemName: "chevron.right")
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
            .padding(12)
            .panel()
        }
        .buttonStyle(.plain)
    }

    // MARK: - Property rows

    private var propertyDivider: some View {
        Divider().overlay(Theme.border).padding(.leading, 40)
    }

    private func statusRow(_ task: Task) -> some View {
        Menu {
            ForEach(TaskStatus.allCases) { s in
                Button {
                    _Concurrency.Task { await data.setStatus(task, to: s) }
                } label: {
                    SwiftUI.Label {
                        Text(s.title)
                    } icon: {
                        Image(systemName: s.symbolName)
                    }
                }
            }
        } label: {
            propertyRowLabel(icon: nil) {
                HStack(spacing: 8) {
                    StatusIcon(status: task.status)
                    Text(task.status.title).foregroundStyle(Theme.textPrimary)
                    Spacer()
                    Image(systemName: "chevron.up.chevron.down")
                        .font(.caption2)
                        .foregroundStyle(Theme.textSecondary)
                }
            } leadingLabel: {
                Text("Status")
            }
        }
    }

    /// The state of a task of a project: any state of the project.
    private func stateRow(_ task: Task) -> some View {
        Menu {
            ForEach(data.states(for: task.projectId)) { state in
                Button {
                    _Concurrency.Task { await data.setState(task, to: state) }
                } label: {
                    SwiftUI.Label {
                        Text(state.name)
                    } icon: {
                        Image(systemName: state.id == task.stateId ? "checkmark" : state.category.symbolName)
                    }
                }
            }
        } label: {
            propertyRowLabel(icon: nil) {
                HStack(spacing: 8) {
                    StatusIcon(status: task.status)
                    Text(task.state.isEmpty ? task.status.title : task.state)
                        .foregroundStyle(Theme.textPrimary)
                    Spacer()
                    Image(systemName: "chevron.up.chevron.down")
                        .font(.caption2)
                        .foregroundStyle(Theme.textSecondary)
                }
            } leadingLabel: {
                Text("State")
            }
        }
    }

    private func assigneeRow(_ task: Task) -> some View {
        let assignee = data.user(for: task.assigneeId)
        return Menu {
            Button {
                _Concurrency.Task { await data.setAssignee(task, to: nil) }
            } label: {
                if task.assigneeId == nil {
                    SwiftUI.Label("No assignee", systemImage: "checkmark")
                } else {
                    Text("No assignee")
                }
            }
            Divider()
            ForEach(data.users) { user in
                Button {
                    _Concurrency.Task { await data.setAssignee(task, to: user.id) }
                } label: {
                    if task.assigneeId == user.id {
                        SwiftUI.Label(user.name, systemImage: "checkmark")
                    } else {
                        Text(user.name)
                    }
                }
            }
        } label: {
            propertyRowLabel(icon: "person") {
                HStack(spacing: 8) {
                    if let assignee {
                        UserAvatar(name: assignee.name.isEmpty ? assignee.email : assignee.name, avatarUrl: assignee.avatarUrl, size: 20)
                    }
                    Text(assignee?.name ?? "No assignee")
                        .foregroundStyle(assignee == nil ? Theme.textSecondary : Theme.textPrimary)
                    Spacer()
                    Image(systemName: "chevron.up.chevron.down")
                        .font(.caption2)
                        .foregroundStyle(Theme.textSecondary)
                }
            } leadingLabel: {
                Text("Assignee")
            }
        }
    }

    /// The sub-tasks of the task, each opening its room, and a way to add one.
    private func subTaskSection(_ task: Task) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text("Sub-tasks")
                    .font(.caption.weight(.medium))
                    .foregroundStyle(Theme.textSecondary)
                if !subTasks.isEmpty {
                    Text("\(subTasks.filter { $0.status == .done }.count)/\(subTasks.count) done")
                        .font(.caption2.monospaced())
                        .foregroundStyle(Theme.textSecondary)
                }
                Spacer()
                Button {
                    creatingSubTask = true
                } label: {
                    SwiftUI.Label("Add", systemImage: "plus")
                        .font(.caption)
                }
                .tint(Theme.accent)
            }
            if !subTasks.isEmpty {
                VStack(spacing: 0) {
                    ForEach(subTasks) { sub in
                        NavigationLink(value: RoomRoute(taskId: sub.id)) {
                            HStack(spacing: 8) {
                                StatusIcon(status: sub.status, size: 13)
                                Text(sub.identifier)
                                    .font(.caption.monospaced())
                                    .foregroundStyle(Theme.textSecondary)
                                Text(sub.title)
                                    .font(.footnote)
                                    .foregroundStyle(Theme.textPrimary)
                                    .lineLimit(1)
                                Spacer(minLength: 4)
                                RoomStatusDot(status: sub.roomStatus)
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 10)
                        }
                        .buttonStyle(.plain)
                        if sub.id != subTasks.last?.id {
                            Divider().overlay(Theme.border)
                        }
                    }
                }
                .panel()
            }
        }
    }

    private func priorityRow(_ task: Task) -> some View {
        Menu {
            ForEach(Priority.allCases.reversed()) { p in
                Button {
                    _Concurrency.Task { await data.setPriority(task, to: p) }
                } label: {
                    Text(p.title)
                }
            }
        } label: {
            propertyRowLabel(icon: nil) {
                HStack(spacing: 8) {
                    PriorityIndicator(priority: task.priority)
                    Text(task.priority.title).foregroundStyle(Theme.textPrimary)
                    Spacer()
                    Image(systemName: "chevron.up.chevron.down")
                        .font(.caption2)
                        .foregroundStyle(Theme.textSecondary)
                }
            } leadingLabel: {
                Text("Priority")
            }
        }
    }

    private func projectRow(_ task: Task) -> some View {
        let project = data.project(for: task.projectId)
        return propertyRowLabel(icon: "folder") {
            HStack(spacing: 8) {
                if let project {
                    ProjectDot(color: project.color, icon: project.icon)
                    Text(project.name).foregroundStyle(Theme.textPrimary)
                } else {
                    Text("No project").foregroundStyle(Theme.textSecondary)
                }
                Spacer()
            }
        } leadingLabel: {
            Text("Project")
        }
    }

    private func propertyRow(icon: String, label: String, value: String) -> some View {
        propertyRowLabel(icon: icon) {
            HStack {
                Text(value).foregroundStyle(Theme.textPrimary)
                Spacer()
            }
        } leadingLabel: {
            Text(label)
        }
    }

    @ViewBuilder
    private func propertyRowLabel<Content: View, Leading: View>(
        icon: String?,
        @ViewBuilder content: () -> Content,
        @ViewBuilder leadingLabel: () -> Leading
    ) -> some View {
        HStack(spacing: 12) {
            Group {
                if let icon {
                    Image(systemName: icon)
                        .foregroundStyle(Theme.textSecondary)
                        .frame(width: 16)
                } else {
                    Color.clear.frame(width: 16)
                }
            }
            leadingLabel()
                .font(.subheadline)
                .foregroundStyle(Theme.textSecondary)
                .frame(width: 70, alignment: .leading)
            content()
                .font(.subheadline)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 12)
        .contentShape(Rectangle())
    }

    // MARK: - Edit sheet

    private func beginEdit(_ task: Task) {
        draftTitle = task.title
        draftDescription = task.description
        editingText = true
    }

    private var editSheet: some View {
        ComposerSheet(
            submitIcon: "checkmark",
            submitLabel: "Save",
            canSubmit: !draftTitle.trimmingCharacters(in: .whitespaces).isEmpty,
            onClose: { editingText = false },
            onSubmit: saveEdits
        ) {
            ComposerCapsule(task?.identifier ?? "Edit issue")
        } content: {
            ComposerTitleField(prompt: "Issue title", text: $draftTitle)
            ComposerBodyField(prompt: "Description…", text: $draftDescription, minLines: 6)
        }
        .presentationDetents([.medium, .large])
    }

    private func saveEdits() {
        guard let task else { return }
        var fields: [String: AnyEncodable] = [:]
        let title = draftTitle.trimmingCharacters(in: .whitespacesAndNewlines)
        if title != task.title { fields["title"] = AnyEncodable(title) }
        if draftDescription != task.description { fields["description"] = AnyEncodable(draftDescription) }
        editingText = false
        guard !fields.isEmpty else { return }
        _Concurrency.Task { await data.updateTask(id: task.id, fields: fields) }
    }
}

// MARK: - Small helpers

struct FieldLabel: View {
    let text: String
    init(_ text: String) { self.text = text }
    var body: some View {
        Text(text)
            .font(.caption.weight(.medium))
            .foregroundStyle(Theme.textSecondary)
    }
}

/// Minimal flow layout for label chips (wraps onto multiple lines).
struct FlowLayout: SwiftUI.Layout {
    var spacing: CGFloat = 6

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout Void) -> CGSize {
        let maxWidth = proposal.width ?? .infinity
        var rows: [[LayoutSubviews.Element]] = [[]]
        var rowWidth: CGFloat = 0
        for sub in subviews {
            let size = sub.sizeThatFits(.unspecified)
            if rowWidth + size.width > maxWidth, !(rows.last?.isEmpty ?? true) {
                rows.append([])
                rowWidth = 0
            }
            rows[rows.count - 1].append(sub)
            rowWidth += size.width + spacing
        }
        var height: CGFloat = 0
        for row in rows {
            let rowHeight = row.map { $0.sizeThatFits(.unspecified).height }.max() ?? 0
            height += rowHeight + spacing
        }
        return CGSize(width: maxWidth == .infinity ? rowWidth : maxWidth, height: max(0, height - spacing))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout Void) {
        let maxWidth = bounds.width
        var x = bounds.minX
        var y = bounds.minY
        var rowHeight: CGFloat = 0
        for sub in subviews {
            let size = sub.sizeThatFits(.unspecified)
            if x + size.width > bounds.minX + maxWidth, x > bounds.minX {
                x = bounds.minX
                y += rowHeight + spacing
                rowHeight = 0
            }
            sub.place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(size))
            x += size.width + spacing
            rowHeight = max(rowHeight, size.height)
        }
    }
}
