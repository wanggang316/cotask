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
    @FocusState private var composerFocused: Bool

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
        .task { await store.load() }
        .task { await store.listen() }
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
                    ForEach(TaskStatus.allCases) { s in
                        Button {
                            _Concurrency.Task { await store.update(["status": AnyEncodable(s.rawValue)]) }
                        } label: {
                            SwiftUI.Label(s.title, systemImage: s == task.status ? "checkmark" : s.symbolName)
                        }
                    }
                } label: {
                    PropertyChip {
                        StatusIcon(status: task.status, size: 13)
                        Text(task.status.title)
                    }
                }
            } else {
                Menu {
                    ForEach(store.states) { state in
                        Button {
                            _Concurrency.Task { await store.move(to: state) }
                        } label: {
                            SwiftUI.Label(state.name, systemImage: state.id == task.stateId ? "checkmark" : state.category.symbolName)
                        }
                    }
                } label: {
                    PropertyChip {
                        StatusIcon(status: task.status, size: 13)
                        Text(task.state.isEmpty ? task.status.title : task.state)
                    }
                }
            }

            Menu {
                ForEach(Priority.allCases.reversed()) { p in
                    Button {
                        _Concurrency.Task { await store.update(["priority": AnyEncodable(p.rawValue)]) }
                    } label: {
                        if p == task.priority {
                            SwiftUI.Label(p.title, systemImage: "checkmark")
                        } else {
                            Text(p.title)
                        }
                    }
                }
            } label: {
                PropertyChip {
                    PriorityIndicator(priority: task.priority)
                    Text(task.priority == .none ? "Priority" : task.priority.title)
                        .foregroundStyle(task.priority == .none ? Theme.textSecondary : Theme.textPrimary)
                }
            }

            let assignee = app.data.user(for: task.assigneeId)
            Menu {
                Button {
                    _Concurrency.Task { await store.update(["assigneeId": AnyEncodable(Optional<String>.none)]) }
                } label: {
                    if task.assigneeId == nil {
                        SwiftUI.Label("No assignee", systemImage: "checkmark")
                    } else {
                        Text("No assignee")
                    }
                }
                Divider()
                ForEach(app.data.users) { user in
                    Button {
                        _Concurrency.Task { await store.update(["assigneeId": AnyEncodable(user.id)]) }
                    } label: {
                        if task.assigneeId == user.id {
                            SwiftUI.Label(user.name, systemImage: "checkmark")
                        } else {
                            Text(user.name)
                        }
                    }
                }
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
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.softCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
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
                LazyVStack(alignment: .leading, spacing: 12) {
                    header
                    Divider().overlay(Theme.border).padding(.horizontal, -16).padding(.top, 8)
                    Text("Activity")
                        .font(.headline)
                        .foregroundStyle(Theme.textSecondary)
                    if let task = store.task {
                        CreatedRow(
                            who: createdByName(task),
                            time: task.createdAt
                        )
                    }
                    ForEach(store.events) { ev in
                        RoomEventRow(
                            event: ev,
                            meId: meId,
                            store: store,
                            onOpenTurn: { openTurn = TurnRef(id: $0) },
                            onOpenFile: { id in
                                if let file = store.files.first(where: { $0.id == id }) { open(file) }
                            }
                        )
                        .id(ev.seq)
                    }
                    Color.clear.frame(height: 1).id("end")
                    // Room for the floating comment box.
                    Color.clear.frame(height: 8)
                }
                .padding(16)
            }
            .scrollDismissesKeyboard(.interactively)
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
            VStack(alignment: .leading, spacing: 14) {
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
                        .font(.title2.weight(.bold))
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

                if task.description.isEmpty {
                    Button {
                        beginEdit(task)
                    } label: {
                        Text("Add a description…")
                            .font(.body)
                            .padding(.top, 2)
                            .foregroundStyle(Theme.textSecondary.opacity(0.7))
                    }
                    .buttonStyle(.plain)
                } else {
                    MarkdownText(content: task.description, style: .body)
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
                    Image(systemName: "chevron.right")
                        .rotationEffect(.degrees(subTasksOpen ? 90 : 0))
                    SectionTitle("Sub-tasks")
                    Text("\(done)/\(store.subTasks.count) done")
                        .font(.caption2.monospaced())
                }
                .font(.caption2)
                .foregroundStyle(Theme.textSecondary)
            }
            if subTasksOpen {
                VStack(spacing: 0) {
                    ForEach(store.subTasks) { sub in
                        NavigationLink {
                            RoomView(taskId: sub.id, onTaskChanged: onTaskChanged).hidesTabBar()
                        } label: {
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
                                Text(sub.state)
                                    .font(.caption2)
                                    .foregroundStyle(Theme.textSecondary)
                                RoomStatusDot(status: sub.roomStatus)
                            }
                            .padding(.horizontal, 10)
                            .padding(.vertical, 8)
                        }
                        if sub.id != store.subTasks.last?.id {
                            Divider().overlay(Theme.border)
                        }
                    }
                }
                .panel()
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
                if !task.pullRequests.isEmpty { SectionTitle("Pull requests") }
                Button {
                    linkingPR = true
                } label: {
                    SwiftUI.Label("Link a pull request", systemImage: "link")
                        .font(.caption)
                        .foregroundStyle(Theme.textSecondary)
                }
            }
            if !task.pullRequests.isEmpty {
                VStack(spacing: 0) {
                    ForEach(task.pullRequests) { pr in
                        PullRequestRow(pr: pr)
                            .contextMenu {
                                Button(role: .destructive) {
                                    _Concurrency.Task { await store.unlinkPullRequest(pr) }
                                } label: {
                                    SwiftUI.Label("Unlink", systemImage: "link.badge.minus")
                                }
                            }
                        if pr.id != task.pullRequests.last?.id {
                            Divider().overlay(Theme.border)
                        }
                    }
                }
                .panel()
            }
        }
    }

    // MARK: - Footer

    /// The decision that waits for the person, then the comment box, which
    /// floats over the end of the page: a round attach button, a capsule
    /// field and a round send button.
    private var footer: some View {
        VStack(spacing: 10) {
            if store.room != nil, store.task != nil {
                RoomDecisionView(store: store)
            }
            composer
        }
        .padding(.horizontal, 16)
        .padding(.top, 8)
        .padding(.bottom, 6)
        .background(alignment: .bottom) {
            LinearGradient(colors: [Theme.background.opacity(0), Theme.background],
                           startPoint: .top, endPoint: .center)
                .ignoresSafeArea()
                .allowsHitTesting(false)
        }
    }

    private var composer: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let hint = composerHint {
                Text(hint)
                    .font(.caption2)
                    .foregroundStyle(Theme.textSecondary)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 3)
                    .background(Theme.background.opacity(0.9), in: Capsule())
                    .frame(maxWidth: .infinity, alignment: .center)
            }
            HStack(alignment: .bottom, spacing: 10) {
                attachMenu
                    .frame(width: 48, height: 48)
                    .floatingCircle()
                TextField(waitsForReply ? "Reply…" : "Add comment…", text: $draft, axis: .vertical)
                    .lineLimit(1...6)
                    .textFieldStyle(.plain)
                    .font(.body)
                    .foregroundStyle(Theme.textPrimary)
                    .focused($composerFocused)
                    .padding(.horizontal, 18)
                    .padding(.vertical, 13)
                    .frame(minHeight: 48)
                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 24, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 24, style: .continuous).strokeBorder(Theme.border))
                    .shadow(color: .black.opacity(0.08), radius: 10, y: 3)
                Button {
                    let text = draft
                    _Concurrency.Task {
                        if await store.post(text) { draft = "" }
                    }
                } label: {
                    Image(systemName: "arrow.up")
                        .font(.system(size: 19, weight: .semibold))
                        .foregroundStyle(canSend ? Color.white : Theme.textSecondary)
                        .frame(width: 48, height: 48)
                        .background(canSend ? Theme.accent : Color.clear, in: Circle())
                }
                .floatingCircle()
                .disabled(!canSend)
                .accessibilityLabel("Send")
            }
        }
    }

    private var attachMenu: some View {
        AttachmentMenu(disabled: store.isUploading) { files in
            _Concurrency.Task { await store.upload(files) }
        } onError: { message in
            store.errorMessage = message
        } label: {
            Group {
                if store.isUploading {
                    ProgressView().tint(Theme.textSecondary)
                } else {
                    Image(systemName: "paperclip")
                        .font(.system(size: 19, weight: .medium))
                        .foregroundStyle(Theme.textPrimary)
                }
            }
            .frame(width: 48, height: 48)
            .contentShape(Circle())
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
        Text(text.uppercased())
            .font(.caption2.weight(.semibold))
            .tracking(0.6)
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
                HStack(spacing: 5) {
                    Circle().fill(RoleColor.color(role.role)).frame(width: 6, height: 6)
                    Text(role.name).foregroundStyle(Theme.textSecondary)
                    Text(role.agentName.isEmpty ? "no agent" : role.agentName)
                        .foregroundStyle(role.agentName.isEmpty ? Theme.warmAccent : Theme.textSecondary.opacity(0.7))
                    if working {
                        Text("working").foregroundStyle(Theme.accent)
                    }
                }
                .font(.caption2)
                .padding(.horizontal, 8)
                .padding(.vertical, 3)
                .overlay(Capsule().strokeBorder(Theme.border))
            }
        }
    }
}

private struct PullRequestRow: View {
    let pr: PullRequest

    var body: some View {
        let link = URL(string: pr.url)
        HStack(spacing: 8) {
            Image(systemName: icon)
                .foregroundStyle(color)
            Text("#\(pr.number)")
                .font(.caption.monospaced())
                .foregroundStyle(Theme.textPrimary)
            Text(pr.title.isEmpty ? pr.repo : pr.title)
                .font(.footnote)
                .foregroundStyle(Theme.textSecondary)
                .lineLimit(1)
            Spacer(minLength: 4)
            if link != nil {
                Image(systemName: "arrow.up.right")
                    .font(.caption2)
                    .foregroundStyle(Theme.textSecondary)
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 8)
        .contentShape(Rectangle())
        .onTapGesture {
            if let link { UIApplication.shared.open(link) }
        }
    }

    private var icon: String {
        switch pr.state {
        case .merged: return "arrow.triangle.merge"
        case .closed: return "xmark.circle"
        case .open: return pr.draft ? "circle.dashed" : "arrow.triangle.pull"
        }
    }

    private var color: Color {
        switch pr.state {
        case .merged: return Color(hex: "#8B5CF6")
        case .closed: return Theme.danger
        case .open: return pr.draft ? Theme.textSecondary : Theme.success
        }
    }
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
            .padding(.horizontal, 11)
            .padding(.vertical, 7)
            .background(Theme.chipFill, in: Capsule())
            .contentShape(Capsule())
    }
}

private extension View {
    /// A round button that floats over the page.
    func floatingCircle() -> some View {
        self
            .background(.regularMaterial, in: Circle())
            .overlay(Circle().strokeBorder(Theme.border))
            .shadow(color: .black.opacity(0.08), radius: 10, y: 3)
    }
}

/// The first entry of the activity: who created the issue, and when.
private struct CreatedRow: View {
    let who: String?
    let time: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: "circle")
                .font(.system(size: 9, weight: .semibold))
                .foregroundStyle(Theme.textSecondary)
                .frame(width: 22)
            VStack(alignment: .leading, spacing: 3) {
                Text(who.map { "\($0) created the issue" } ?? "The issue was created")
                    .font(.subheadline)
                    .foregroundStyle(Theme.textPrimary)
                Text(TimeFormatting.full(time))
                    .font(.footnote)
                    .foregroundStyle(Theme.textSecondary)
            }
        }
    }
}
