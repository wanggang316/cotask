import SwiftUI
import PhotosUI
import QuickLook
import UniformTypeIdentifiers

/// A turn whose detail is open.
private struct TurnRef: Identifiable {
    let id: String
}

/// The detail of one issue: its title, description and properties, then its
/// activity, the list of what people and agents did and wrote on it. Below
/// are the decision that waits for the person and the comment box. A tap on
/// a turn opens the work of that turn. (In the code and the API the activity
/// is still called the room of the task.)
struct RoomView: View {
    @Environment(AppStore.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var store: RoomStore
    private let onTaskChanged: (Task) -> Void

    @State private var draft = ""
    @State private var openTurn: TurnRef?
    @State private var previewURL: URL?
    @State private var gallery: ImageGallery?
    @State private var linkingPR = false
    @State private var prURL = ""
    @State private var subTasksOpen = false
    @State private var editingText = false
    @State private var draftTitle = ""
    @State private var draftDescription = ""
    @State private var showDeleteConfirm = false
    @State private var creatingSubTask = false
    @State private var showSteerSheet = false
    @State private var steerDraft = ""
    @State private var steerInterrupt = false
    @State private var forceCloseReason = ""
    @FocusState private var composerFocused: Bool
    /// The end of the activity is on screen.
    @State private var end = ScrollEndState()

    init(taskId: String, onTaskChanged: @escaping (Task) -> Void = { _ in }) {
        self.onTaskChanged = onTaskChanged
        _store = State(initialValue: RoomStore(taskId: taskId, onTaskChanged: onTaskChanged))
    }

    private var meId: String? {
        if case .authenticated(let user) = app.phase { return user.id }
        return nil
    }

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()
            if store.isLoading && store.task == nil {
                ProgressView().tint(Theme.textSecondary)
            } else {
                timeline
            }
        }
        .safeAreaInset(edge: .bottom) { footer }
        .navigationTitle(store.task?.identifier ?? "Issue")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) { moreMenu }
        }
        .confirmationDialog("Delete this issue?", isPresented: $showDeleteConfirm, titleVisibility: .visible) {
            Button("Delete", role: .destructive) {
                guard let task = store.task else { return }
                _Concurrency.Task {
                    if await app.data.deleteTask(task) { dismiss() }
                }
            }
            Button("Cancel", role: .cancel) {}
        }
        .sheet(isPresented: $editingText) { editSheet }
        .sheet(isPresented: $creatingSubTask, onDismiss: {
            _Concurrency.Task { await store.reloadSubTasks() }
        }) {
            if let task = store.task {
                CreateTaskView(projectId: task.projectId, parentId: task.id)
            }
        }
        .task {
            await app.data.ensureAgentsLoaded()
            await store.load()
        }
        .task { await store.listen() }
        .task(id: meId) { if let meId { store.openOutbox(userId: meId) } }
        .refreshable { await store.refresh() }
        .onChange(of: store.sessionExpired) { _, expired in
            if expired { _Concurrency.Task { await app.handleUnauthorized() } }
        }
        .sheet(item: $openTurn) { turn in
            TurnDetailView(store: store, jobId: turn.id)
        }
        .quickLookPreview($previewURL)
        .fullScreenCover(item: $gallery) { gallery in
            ImageViewer(sources: gallery.sources, start: gallery.start)
        }
        .alert("Link a pull request", isPresented: $linkingPR) {
            TextField("https://github.com/owner/repo/pull/1", text: $prURL)
                .textInputAutocapitalization(.never)
                .keyboardType(.URL)
            Button("Link") {
                let url = prURL
                prURL = ""
                _Concurrency.Task { _ = await store.linkPullRequest(url) }
            }
            Button("Cancel", role: .cancel) { prURL = "" }
        }
        .sheet(isPresented: $showSteerSheet) {
            NavigationStack {
                Form {
                    Section("Guidance for running worker") {
                        TextField("Enter steering instruction…", text: $steerDraft, axis: .vertical)
                            .lineLimit(3...6)
                        Toggle("Interrupt and restart turn", isOn: $steerInterrupt)
                    }
                }
                .navigationTitle("Steer Worker")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) {
                        Button("Cancel") { showSteerSheet = false }
                    }
                    ToolbarItem(placement: .topBarTrailing) {
                        Button("Send") {
                            let text = steerDraft
                            let interrupt = steerInterrupt
                            showSteerSheet = false
                            steerDraft = ""
                            steerInterrupt = false
                            _Concurrency.Task { _ = await store.steer(text: text, interrupt: interrupt) }
                        }
                        .disabled(steerDraft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                }
            }
            .presentationDetents([.medium])
        }
        .sheet(item: $store.pendingCloseGuard) { prompt in
            NavigationStack {
                Form {
                    Section("Open blockers") {
                        Text(prompt.message)
                            .font(.callout)
                            .foregroundStyle(Theme.textSecondary)
                        ForEach(prompt.blockers, id: \.self) { blocker in
                            HStack(alignment: .top, spacing: 8) {
                                Image(systemName: "exclamationmark.triangle.fill")
                                    .foregroundStyle(Theme.warmAccent)
                                Text(blocker)
                                    .font(.footnote)
                            }
                        }
                    }
                    Section("Close reason (required to force close)") {
                        TextField("Why is it safe to close now?", text: $forceCloseReason, axis: .vertical)
                            .lineLimit(2...4)
                    }
                }
                .navigationTitle("Force move to \(prompt.targetState.name)")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) {
                        Button("Cancel") {
                            forceCloseReason = ""
                            store.pendingCloseGuard = nil
                        }
                    }
                    ToolbarItem(placement: .topBarTrailing) {
                        Button("Force close", role: .destructive) {
                            let target = prompt.targetState
                            let reason = forceCloseReason.trimmingCharacters(in: .whitespacesAndNewlines)
                            forceCloseReason = ""
                            store.pendingCloseGuard = nil
                            _Concurrency.Task {
                                await store.move(to: target, force: true, closeReason: reason)
                            }
                        }
                        .disabled(forceCloseReason.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                }
            }
            .presentationDetents([.medium])
        }
    }

    // MARK: - Menu

    @ViewBuilder
    private var moreMenu: some View {
        if let task = store.task {
            Menu {
                Button {
                    beginEdit(task)
                } label: { SwiftUI.Label("Edit title & description", systemImage: "pencil") }
                Button {
                    creatingSubTask = true
                } label: { SwiftUI.Label("Add a sub-task", systemImage: "plus") }
                Button(role: .destructive) {
                    showDeleteConfirm = true
                } label: { SwiftUI.Label("Delete issue", systemImage: "trash") }
            } label: {
                Image(systemName: "ellipsis")
            }
            .accessibilityLabel("More")
        }
    }

    // MARK: - Properties

    /// The properties of the issue, each a menu that saves at once.
    private func properties(_ task: Task) -> some View {
        FlowLayout(spacing: 8) {
            if store.states.isEmpty {
                Menu {
                    StatusMenuItems(selection: Binding(
                        get: { task.status },
                        set: { s in _Concurrency.Task { await store.update(["status": AnyEncodable(s.rawValue)]) } }
                    ))
                } label: {
                    PropertyChip {
                        StatusIcon(status: task.status, size: 13)
                        Text(task.status.title)
                    }
                }
            } else {
                Menu {
                    StateMenuItems(states: store.states, selection: Binding(
                        get: { task.stateId ?? "" },
                        set: { id in
                            guard let state = store.states.first(where: { $0.id == id }) else { return }
                            _Concurrency.Task { await store.move(to: state) }
                        }
                    ))
                } label: {
                    PropertyChip {
                        StatusIcon(status: task.status, size: 13)
                        Text(task.state.isEmpty ? task.status.title : task.state)
                    }
                }
            }

            Menu {
                PriorityMenuItems(selection: Binding(
                    get: { task.priority },
                    set: { p in _Concurrency.Task { await store.update(["priority": AnyEncodable(p.rawValue)]) } }
                ))
            } label: {
                PropertyChip {
                    PriorityIndicator(priority: task.priority)
                    Text(task.priority == .none ? "Priority" : task.priority.title)
                        .foregroundStyle(task.priority == .none ? Theme.textSecondary : Theme.textPrimary)
                }
            }

            let assignee = app.data.user(for: task.assigneeId)
            Menu {
                AssigneeMenuItems(users: app.data.users, selection: Binding(
                    get: { task.assigneeId ?? "" },
                    set: { id in
                        _Concurrency.Task {
                            await store.update(["assigneeId": AnyEncodable(id.isEmpty ? String?.none : String?.some(id))])
                        }
                    }
                ))
            } label: {
                PropertyChip {
                    if let assignee {
                        UserAvatar(name: assignee.name.isEmpty ? assignee.email : assignee.name,
                                   avatarUrl: assignee.avatarUrl, size: 20)
                        Text(assignee.name)
                    } else {
                        Image(systemName: "person.crop.circle.dashed")
                            .foregroundStyle(Theme.textSecondary)
                        Text("Assignee").foregroundStyle(Theme.textSecondary)
                    }
                }
            }

            let assignedAgent = app.data.agent(for: task.assigneeAgentId)
            let bindableAgents = app.data.agents.filter { !$0.isArchived && $0.canBind }
            Menu {
                Button {
                    _Concurrency.Task {
                        await store.update(["assigneeAgentId": AnyEncodable(String?.none)])
                    }
                } label: {
                    if task.assigneeAgentId == nil {
                        SwiftUI.Label("No agent", systemImage: "checkmark")
                    } else {
                        Text("No agent")
                    }
                }
                if !bindableAgents.isEmpty {
                    Divider()
                    ForEach(bindableAgents) { agent in
                        Button {
                            _Concurrency.Task {
                                await store.update(["assigneeAgentId": AnyEncodable(agent.id)])
                            }
                        } label: {
                            if task.assigneeAgentId == agent.id {
                                SwiftUI.Label(agent.name, systemImage: "checkmark")
                            } else {
                                Text(agent.name)
                            }
                        }
                    }
                }
            } label: {
                PropertyChip {
                    Image(systemName: "cpu")
                        .foregroundStyle(assignedAgent != nil ? Theme.accent : Theme.textSecondary)
                    if let assignedAgent {
                        Text(assignedAgent.name)
                    } else if task.assigneeAgentId != nil {
                        Text("Agent")
                    } else {
                        Text("Agent").foregroundStyle(Theme.textSecondary)
                    }
                }
            }

            let closeLabel: String = switch task.closeOnMerge {
            case .none: "PR merge: Inherit"
            case .some(true): "PR merge: Auto-close"
            case .some(false): "PR merge: Keep open"
            }
            Menu {
                Button {
                    _Concurrency.Task {
                        await store.update(["closeOnMerge": AnyEncodable(Bool?.none)])
                    }
                } label: {
                    if task.closeOnMerge == nil { SwiftUI.Label("Inherit", systemImage: "checkmark") } else { Text("Inherit") }
                }
                Button {
                    _Concurrency.Task {
                        await store.update(["closeOnMerge": AnyEncodable(true)])
                    }
                } label: {
                    if task.closeOnMerge == true { SwiftUI.Label("Auto-close", systemImage: "checkmark") } else { Text("Auto-close") }
                }
                Button {
                    _Concurrency.Task {
                        await store.update(["closeOnMerge": AnyEncodable(false)])
                    }
                } label: {
                    if task.closeOnMerge == false { SwiftUI.Label("Keep open", systemImage: "checkmark") } else { Text("Keep open") }
                }
            } label: {
                PropertyChip {
                    Image(systemName: "arrow.triangle.merge")
                        .foregroundStyle(task.closeOnMerge == nil ? Theme.textSecondary : Theme.textPrimary)
                    Text(closeLabel)
                        .foregroundStyle(task.closeOnMerge == nil ? Theme.textSecondary : Theme.textPrimary)
                }
            }

            if let project = app.data.project(for: task.projectId) {
                PropertyChip {
                    ProjectDot(color: project.color, icon: project.icon)
                    Text(project.name)
                }
            }
            if let due = task.dueDateDisplay {
                PropertyChip {
                    Image(systemName: "calendar").foregroundStyle(Theme.textSecondary)
                    Text(due)
                }
            }
            if let estimate = task.estimate {
                PropertyChip {
                    Image(systemName: "gauge").foregroundStyle(Theme.textSecondary)
                    Text("\(estimate)")
                }
            }
            ForEach(task.labels) { label in
                PropertyChip {
                    Circle().fill(Theme.custom(label.color)).frame(width: 9, height: 9)
                    Text(label.name)
                }
            }
        }
        .padding(8)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.softCard, in: RoundedRectangle(cornerRadius: ActivityStyle.radius, style: .continuous))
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
            ComposerCapsule(store.task?.identifier ?? "Edit issue")
        } content: {
            ComposerTitleField(prompt: "Issue title", text: $draftTitle)
            ComposerBodyField(prompt: "Description…", text: $draftDescription, minLines: 6)
        }
        .presentationDetents([.medium, .large])
    }

    private func saveEdits() {
        guard let task = store.task else { return }
        var fields: [String: AnyEncodable] = [:]
        let title = draftTitle.trimmingCharacters(in: .whitespacesAndNewlines)
        if title != task.title { fields["title"] = AnyEncodable(title) }
        if draftDescription != task.description { fields["description"] = AnyEncodable(draftDescription) }
        editingText = false
        _Concurrency.Task { await store.update(fields) }
    }

    // MARK: - Timeline

    private var timeline: some View {
        ScrollViewReader { proxy in
            ScrollView {
                // A plain stack: an issue has a bounded activity, and the
                // estimated heights of a lazy stack jump as rows appear,
                // which made the end of the page flicker in and out.
                VStack(alignment: .leading, spacing: 14) {
                    header
                    Divider().overlay(Theme.border).padding(.top, 10)
                    Text("Activity")
                        .font(.headline)
                        .foregroundStyle(Theme.textPrimary)
                        .padding(.top, 4)
                    if let task = store.task {
                        CreatedRow(
                            who: createdByName(task),
                            avatarName: task.createdBy.flatMap { app.data.user(for: $0) }.map { $0.name.isEmpty ? $0.email : $0.name },
                            avatarUrl: task.createdBy.flatMap { app.data.user(for: $0)?.avatarUrl },
                            time: task.createdAt
                        )
                    }
                    ForEach(store.events) { ev in
                        RoomEventRow(
                            event: ev,
                            meId: meId,
                            store: store,
                            users: app.data.users,
                            onOpenTurn: { openTurn = TurnRef(id: $0) },
                            onOpenFile: { id in
                                if let file = store.files.first(where: { $0.id == id }) { open(file) }
                            }
                        )
                        .id(ev.seq)
                    }
                    ScrollEndMarker()
                }
                .padding(16)
                .reportsScrollEnd()
            }
            .observesScrollEnd(end)
            .scrollDismissesKeyboard(.interactively)
            .dismissesKeyboardOnTap()
            .scrollToEndButton(end, enabled: !store.isLoading && !store.events.isEmpty, proxy: proxy)
            // The issue opens at its top; a new entry of the activity, such
            // as the comment just sent, scrolls to the end.
            .onChange(of: store.events.count) { old, new in
                guard !store.isLoading, old > 0 || new > 0, new > old else { return }
                withAnimation { proxy.scrollTo("end", anchor: .bottom) }
            }
        }
    }

    // MARK: - Header

    @ViewBuilder
    private var header: some View {
        if let task = store.task {
            VStack(alignment: .leading, spacing: 16) {
                HStack(spacing: 8) {
                    Text(task.identifier)
                        .font(.subheadline)
                        .foregroundStyle(Theme.textSecondary)
                    if let room = store.room {
                        RoomStatusChip(status: room.status)
                        if room.status == .working, !room.detail.isEmpty {
                            Text(room.detail)
                                .font(.caption2)
                                .foregroundStyle(Theme.textSecondary)
                                .lineLimit(1)
                        }
                    }
                }
                Button {
                    beginEdit(task)
                } label: {
                    Text(task.title)
                        .font(.title2.weight(.semibold))
                        .foregroundStyle(Theme.textPrimary)
                        .multilineTextAlignment(.leading)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .buttonStyle(.plain)
                .accessibilityHint("Edits the title and the description")

                if let parent = store.parent {
                    NavigationLink {
                        RoomView(taskId: parent.id, onTaskChanged: onTaskChanged).hidesTabBar()
                    } label: {
                        Text("Sub-task of ")
                            .foregroundStyle(Theme.textSecondary)
                        + Text(parent.identifier).font(.caption.monospaced())
                            .foregroundStyle(Theme.textPrimary)
                    }
                    .font(.caption)
                }

                properties(task)

                if !task.doneMeans.isEmpty {
                    HStack(alignment: .top, spacing: 8) {
                        Image(systemName: "target")
                            .font(.caption)
                            .foregroundStyle(Theme.accent)
                            .padding(.top, 2)
                        Text("Done means: \(task.doneMeans)")
                            .font(.footnote)
                            .foregroundStyle(Theme.textPrimary)
                    }
                    .padding(10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .panel()
                }

                if !task.waitingNote.isEmpty {
                    HStack(alignment: .top, spacing: 8) {
                        Image(systemName: "clock")
                            .font(.caption)
                            .foregroundStyle(Theme.warmAccent)
                            .padding(.top, 2)
                        Text("Waiting: \(task.waitingNote)")
                            .font(.footnote)
                            .foregroundStyle(Theme.textPrimary)
                    }
                    .padding(10)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .panel()
                }

                if let warnings = store.room?.hygieneWarnings, !warnings.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        ForEach(warnings, id: \.self) { warning in
                            Notice(text: warning)
                        }
                    }
                }

                if task.description.isEmpty {
                    Button {
                        beginEdit(task)
                    } label: {
                        Text("Add a description…")
                            .font(.callout)
                            .padding(.top, 2)
                            .foregroundStyle(Theme.textSecondary.opacity(0.7))
                    }
                    .buttonStyle(.plain)
                } else {
                    MarkdownText(content: task.description, style: .callout)
                }

                if let room = store.room, !room.roles.isEmpty {
                    RoleChips(room: room)
                }

                if !store.subTasks.isEmpty { subTasks }

                files

                if task.projectId != nil { pullRequests(task) }

                if task.projectId != nil, task.status != .done, task.status != .canceled {
                    RoomWakeups(taskId: task.id, refresh: store.events.count)
                }

                if let waiting = store.room?.run?.waiting, !waiting.isEmpty {
                    Notice(text: waiting)
                }

                if let error = store.errorMessage {
                    ErrorBanner(message: error) { store.errorMessage = nil }
                        .padding(.horizontal, -16)
                }
            }
        }
    }

    private var subTasks: some View {
        let done = store.subTasks.filter { $0.status == .done }.count
        return VStack(alignment: .leading, spacing: 6) {
            Button {
                withAnimation { subTasksOpen.toggle() }
            } label: {
                HStack(spacing: 6) {
                    SectionTitle("Sub-tasks")
                    Text("\(done)/\(store.subTasks.count)")
                        .font(.footnote.monospacedDigit())
                    Image(systemName: "chevron.right")
                        .font(.caption2.weight(.semibold))
                        .rotationEffect(.degrees(subTasksOpen ? 90 : 0))
                }
                .foregroundStyle(Theme.textSecondary)
            }
            if subTasksOpen {
                VStack(spacing: 0) {
                    ForEach(store.subTasks) { sub in
                        NavigationLink {
                            RoomView(taskId: sub.id, onTaskChanged: onTaskChanged).hidesTabBar()
                        } label: {
                            HStack(spacing: 10) {
                                StatusIcon(status: sub.status, size: 14)
                                Text(sub.identifier)
                                    .font(.footnote.monospacedDigit())
                                    .foregroundStyle(Theme.textSecondary)
                                Text(sub.title)
                                    .font(.subheadline)
                                    .foregroundStyle(Theme.textPrimary)
                                    .lineLimit(1)
                                Spacer(minLength: 4)
                                RoomStatusDot(status: sub.roomStatus)
                            }
                            .padding(.horizontal, ActivityStyle.padding)
                            .padding(.vertical, 11)
                        }
                        if sub.id != store.subTasks.last?.id {
                            Divider().overlay(Theme.border).padding(.leading, ActivityStyle.padding + ActivityStyle.iconColumn + 10)
                        }
                    }
                }
                .softCard()
            }
        }
    }

    @ViewBuilder
    private var files: some View {
        if !store.files.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                SectionTitle("Files")
                AttachmentList(files: store.files, onOpen: open) { file in
                    _Concurrency.Task { await store.deleteFile(file) }
                }
            }
        }
    }

    private func pullRequests(_ task: Task) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                if !task.pullRequests.isEmpty {
                    SectionTitle("Pull requests")
                    Spacer()
                }
                Button {
                    linkingPR = true
                } label: {
                    SwiftUI.Label(task.pullRequests.isEmpty ? "Link a pull request" : "Link", systemImage: "link")
                        .font(.footnote)
                        .foregroundStyle(Theme.textSecondary)
                }
            }
            if !task.pullRequests.isEmpty {
                VStack(spacing: 0) {
                    ForEach(task.pullRequests) { pr in
                        PullRequestRow(pr: pr)
                            .contextMenu {
                                if pr.state == .open {
                                    Button {
                                        _Concurrency.Task {
                                            _ = try? await APIClient.shared.watchPR(taskId: task.id, prNumber: pr.number)
                                            await store.refresh()
                                        }
                                    } label: {
                                        SwiftUI.Label("Watch PR", systemImage: "eye")
                                    }
                                }
                                Button(role: .destructive) {
                                    _Concurrency.Task { await store.unlinkPullRequest(pr) }
                                } label: {
                                    SwiftUI.Label("Unlink", systemImage: "link.badge.minus")
                                }
                            }
                        if pr.id != task.pullRequests.last?.id {
                            Divider().overlay(Theme.border).padding(.leading, ActivityStyle.padding + ActivityStyle.iconColumn + 10)
                        }
                    }
                }
                .softCard()
            }
        }
    }

    // MARK: - Footer

    /// The decision that waits for the person, then the comment box, which
    /// floats over the end of the page: one frosted capsule with the attach
    /// button, the field and the send button inside it.
    private var footer: some View {
        VStack(spacing: 10) {
            if store.room != nil, store.task != nil {
                RoomDecisionView(store: store)
            }
            if store.room?.run?.waitKind == "turn" {
                Button {
                    showSteerSheet = true
                } label: {
                    HStack(spacing: 6) {
                        Image(systemName: "arrow.triangle.turn.up.right.diamond")
                        Text("Steer running \(store.room?.run?.role ?? "worker")")
                    }
                    .font(.caption.weight(.medium))
                    .foregroundStyle(Theme.accent)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 6)
                    .background(Theme.softCard, in: Capsule())
                }
                .buttonStyle(.plain)
            }
            PendingMessagesView(outbox: store.outbox)
            composer
        }
        .padding(.horizontal, 16)
        .padding(.top, 8)
        .padding(.bottom, 6)
        .composerBackdrop()
    }

    private var composer: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let hint = composerHint {
                Text(hint)
                    .font(.caption2)
                    .foregroundStyle(Theme.textSecondary)
                    .multilineTextAlignment(.center)
                    .frame(maxWidth: .infinity, alignment: .center)
                    .padding(.horizontal, 12)
            }
            HStack(alignment: .bottom, spacing: 8) {
                attachMenu
                ComposerBarField(
                    placeholder: waitsForReply ? "Reply…" : "Add comment…",
                    text: $draft,
                    focused: $composerFocused
                )
                Button {
                    if store.post(draft) { draft = "" }
                } label: {
                    ComposerBarIcon(systemImage: "arrow.up", filled: canSend, enabled: canSend)
                }
                .buttonStyle(.plain)
                .disabled(!canSend)
                .accessibilityLabel("Send")
            }
            .padding(ComposerBar.inset)
            .composerCapsule()
            .contentShape(Rectangle())
            .onTapGesture { composerFocused = true }
        }
    }

    private var attachMenu: some View {
        AttachmentMenu(disabled: store.isUploading) { files in
            _Concurrency.Task { await store.upload(files) }
        } onError: { message in
            store.errorMessage = message
        } label: {
            ComposerBarIcon(systemImage: "plus", busy: store.isUploading)
        }
        .accessibilityLabel("Attach files")
    }

    private var waitsForReply: Bool { store.room?.run?.waitKind == "input" }

    private var canSend: Bool {
        !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !store.isPosting
    }

    /// A line above the comment box, only when the person should know it.
    private var composerHint: String? {
        if store.isUploading { return "Uploading…" }
        if let room = store.room, !room.hasWorkflow {
            return store.task?.projectId == nil
                ? "Comments stay with the issue. Add it to a project for agents to work on it."
                : "No agent works on this project yet. An owner or admin sets up its workflow."
        }
        if waitsForReply { return "An agent waits for your reply." }
        return nil
    }

    /// The name of the person who created the issue, or nil when an agent or
    /// a schedule created it.
    private func createdByName(_ task: Task) -> String? {
        guard let id = task.createdBy else { return nil }
        if id == meId { return "You" }
        guard let user = app.data.user(for: id) else { return nil }
        return user.name.isEmpty ? user.email : user.name
    }

    // MARK: - Files

    /// An image opens full screen with the other images; another file opens
    /// in Quick Look.
    private func open(_ file: Attachment) {
        if file.isImage {
            gallery = ImageGallery(files: store.files, start: file)
        } else {
            _Concurrency.Task { await preview(file) }
        }
    }

    private func preview(_ file: Attachment) async {
        do {
            previewURL = try await AttachmentFiles.localURL(for: file)
        } catch {
            store.errorMessage = "Could not open \(file.name)."
        }
    }
}

// MARK: - Small views

func fileIcon(_ contentType: String) -> String {
    if contentType.hasPrefix("image/") { return "photo" }
    if contentType.hasPrefix("video/") { return "film" }
    if contentType.hasPrefix("text/") || contentType.contains("json") { return "doc.text" }
    if contentType.contains("pdf") { return "doc.richtext" }
    return "doc"
}

struct SectionTitle: View {
    let text: String
    init(_ text: String) { self.text = text }
    var body: some View {
        Text(text)
            .font(.footnote.weight(.semibold))
            .foregroundStyle(Theme.textSecondary)
    }
}

struct RoomStatusDot: View {
    let status: RoomStatus
    var body: some View {
        Circle()
            .fill(Theme.roomStatus(status))
            .frame(width: 7, height: 7)
            .accessibilityLabel("Agents: \(status.title)")
    }
}

/// The status of the bot of a project, as a dot on the corner of the tile
/// of the project. A ring in the color of the background separates it from
/// the tile. Working pulses, unless the person reduces motion.
struct BotStatusDot: View {
    let status: BotStatus
    var size: CGFloat = 10
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var pulse = false

    private var color: Color {
        switch status {
        case .idle: return Theme.roomStatus(.idle)
        case .working: return Theme.roomStatus(.working)
        case .needsInput: return Theme.roomStatus(.needsInput)
        case .error: return Theme.roomStatus(.error)
        }
    }

    var body: some View {
        let animate = status == .working && !reduceMotion
        ZStack {
            if animate {
                Circle()
                    .fill(color.opacity(0.5))
                    .scaleEffect(pulse ? 2.2 : 1)
                    .opacity(pulse ? 0 : 1)
            }
            Circle()
                .fill(color)
                .padding(1.5)
                .background(Circle().fill(Theme.background))
        }
        .frame(width: size, height: size)
        .task(id: animate) {
            guard animate else { return }
            pulse = false
            withAnimation(.easeOut(duration: 1.2).repeatForever(autoreverses: false)) { pulse = true }
        }
        .accessibilityElement()
        .accessibilityLabel("Bot: \(status.title)")
        .accessibilityIdentifier("bot-status-\(status.rawValue)")
    }
}

struct RoomStatusChip: View {
    let status: RoomStatus
    var body: some View {
        HStack(spacing: 5) {
            RoomStatusDot(status: status)
            Text(status.title)
                .font(.caption2.weight(.medium))
                .foregroundStyle(Theme.roomStatus(status))
        }
        .padding(.horizontal, 7)
        .padding(.vertical, 3)
        .background(Theme.roomStatus(status).opacity(0.12))
        .clipShape(Capsule())
    }
}

/// A warm notice, for something a person should know.
struct Notice: View {
    let text: String
    var body: some View {
        Text(text)
            .font(.footnote)
            .foregroundStyle(Theme.textPrimary)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(10)
            .background(Theme.warmAccent.opacity(0.08))
            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Theme.warmAccent.opacity(0.4)))
    }
}

/// The roles that work on the issue, the owner first, each with its agent.
private struct RoleChips: View {
    let room: Room

    var body: some View {
        let roles = room.roles.filter { $0.role == ownerRole } + room.roles.filter { $0.role != ownerRole }
        FlowLayout(spacing: 6) {
            ForEach(roles) { role in
                let working = role.role == ownerRole && (room.owner?.working ?? false)
                HStack(spacing: 6) {
                    AgentIconTile(provider: role.agentProvider, size: 18, circle: true)
                    Text(role.name.capitalizedFirst).foregroundStyle(Theme.textPrimary)
                    Text(role.agentName.isEmpty ? "No agent" : role.agentName)
                        .foregroundStyle(role.agentName.isEmpty ? Theme.warmAccent : Theme.textSecondary)
                    if working {
                        Text("Working").foregroundStyle(Theme.accent)
                    }
                }
                .font(.footnote)
                .lineLimit(1)
                .padding(.leading, 4)
                .padding(.trailing, 10)
                .padding(.vertical, 4)
                .background(Theme.chipFill.opacity(0.6), in: Capsule())
            }
        }
    }
}

private struct PullRequestRow: View {
    let pr: PullRequest

    var body: some View {
        let link = URL(string: pr.url)
        HStack(spacing: 10) {
            GitHubIcon(state.icon, color: state.color)
                .frame(width: ActivityStyle.iconColumn)
            VStack(alignment: .leading, spacing: 2) {
                Text(pr.title.isEmpty ? "Pull request #\(pr.number)" : pr.title)
                    .font(.subheadline)
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1)
                Text(shortRepo(pr.repo) + "#\(pr.number)")
                    .font(.footnote.monospacedDigit())
                    .foregroundStyle(Theme.textSecondary)
            }
            Spacer(minLength: 4)
            GitHubStatePill(state: state)
        }
        .padding(.horizontal, ActivityStyle.padding)
        .padding(.vertical, 10)
        .contentShape(Rectangle())
        .onTapGesture {
            if let link { UIApplication.shared.open(link) }
        }
    }

    private var state: GitHubState { GitHubState(pr: pr) }
}

/// The color of a role in a room, as in the web app.
enum RoleColor {
    private static let known: [String: String] = [
        "dispatcher": "#2f62f0",
        "owner": "#2f62f0",
        "implementer": "#f2704a",
        "reviewer": "#22b573",
        "merger": "#5b8bff",
        "bot": "#14b8a6",
    ]
    private static let palette = ["#f59e1b", "#8b5cf6", "#14b8a6", "#ec4899"]

    static func color(_ role: String) -> Color {
        if let hex = known[role] { return Color(hex: hex) }
        var h: UInt32 = 0
        for scalar in role.unicodeScalars { h = h &* 31 &+ scalar.value }
        return Color(hex: palette[Int(h % UInt32(palette.count))])
    }
}

/// Markdown of an agent or a person, as wide as the space: headings, lists,
/// code, quotes, tables and images, as the web app renders them.
struct MarkdownText: View {
    let content: String
    var style: Font.TextStyle = .subheadline

    var body: some View {
        MarkdownView(content: content, style: style)
            .textSelection(.enabled)
            .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// One property of an issue, as a small capsule.
private struct PropertyChip<Content: View>: View {
    @ViewBuilder let content: Content

    var body: some View {
        HStack(spacing: 6) { content }
            .font(.subheadline)
            .foregroundStyle(Theme.textPrimary)
            .lineLimit(1)
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(Theme.chipFill, in: Capsule())
            .contentShape(Capsule())
    }
}


/// The first entry of the activity: who created the issue, and when.
private struct CreatedRow: View {
    let who: String?
    /// The name of the person, for the initials of the avatar ("You" is not a name).
    var avatarName: String?
    var avatarUrl: String?
    let time: String

    var body: some View {
        ActivityLine(time: time) {
            if let who {
                UserAvatar(name: avatarName ?? who, avatarUrl: avatarUrl, size: ActivityStyle.lineAvatar)
            } else {
                Image(systemName: "plus.circle")
                    .font(.system(size: 13, weight: .medium))
                    .foregroundStyle(Theme.textSecondary)
            }
        } text: {
            if let who {
                Text(who).fontWeight(.medium).foregroundColor(Theme.textPrimary) + Text(" created the issue")
            } else {
                Text("The issue was created")
            }
        }
    }
}

extension View {
    /// The soft card of the issue page: soft fill and the corners of the
    /// activity, for a list such as the sub-issues or the pull requests.
    func softCard() -> some View {
        background(Theme.softCard, in: RoundedRectangle(cornerRadius: ActivityStyle.radius, style: .continuous))
            .clipShape(RoundedRectangle(cornerRadius: ActivityStyle.radius, style: .continuous))
    }
}
