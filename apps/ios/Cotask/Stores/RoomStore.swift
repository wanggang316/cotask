import Foundation
import Observation

private struct WorkerReplyRequest: Encodable, Sendable {
    let answer: String
    let questionId: String
}

private struct WorkerReplyResponse: Decodable, Sendable {
    let status: String
}

/// Pending force-close confirmation returned when the server's close guard
/// blocks transitioning an issue to a terminal state.
struct CloseGuardPrompt: Identifiable, Equatable {
    let id = UUID()
    let targetState: ProjectState
    let message: String
    let blockers: [String]
}

/// The state of one open room: the task, the room, its timeline, the states
/// of the project and the files. The server tells when the room changes;
/// the store then reads it again, because a workflow can have moved the task.
@MainActor
@Observable
final class RoomStore {
    let taskId: String

    var task: Task?
    var room: Room?
    var events: [RoomEvent] = []
    var states: [ProjectState] = []
    var files: [Attachment] = []
    var subTasks: [Task] = []
    var parent: Task?

    var isLoading = true
    var isResolving = false
    var isUploading = false
    var errorMessage: String?
    var sessionExpired = false
    var pendingCloseGuard: CloseGuardPrompt?

    private let api: APIClient
    /// Called with the task each time it is read again, so lists stay current.
    private let onTaskChanged: (Task) -> Void

    init(taskId: String, api: APIClient = .shared, onTaskChanged: @escaping (Task) -> Void = { _ in }) {
        self.taskId = taskId
        self.api = api
        self.onTaskChanged = onTaskChanged
    }

    // MARK: - Reading

    /// Reads everything of the room.
    func load() async {
        let api = self.api
        let id = taskId
        await run {
            async let task = api.task(id: id)
            async let room = api.room(taskId: id)
            async let events = api.roomEvents(taskId: id)
            async let files = api.attachments(taskId: id)
            async let subTasks = api.subTasks(parentId: id)
            let t = try await task
            self.task = t
            self.room = try await room
            self.events = try await events
            self.reconcileOutbox()
            self.files = try await files
            self.subTasks = (try? await subTasks) ?? []
            self.onTaskChanged(t)
            await self.loadStates(projectId: t.projectId)
            await self.loadParent(t.parentId)
        }
        isLoading = false
    }

    /// Reads the parts that a change of the room can change. The timeline
    /// reads only the events after the last one it has.
    func refresh() async {
        let api = self.api
        let id = taskId
        let after = events.last?.seq ?? 0
        let previousProject = task?.projectId
        await run {
            async let task = api.task(id: id)
            async let room = api.room(taskId: id)
            async let newEvents = api.roomEvents(taskId: id, after: after)
            async let files = api.attachments(taskId: id)
            let t = try await task
            self.task = t
            self.room = try await room
            self.append(try await newEvents)
            self.files = try await files
            self.onTaskChanged(t)
            if t.projectId != previousProject {
                await self.loadStates(projectId: t.projectId)
            }
        }
    }

    private func loadStates(projectId: String?) async {
        guard let projectId else {
            states = []
            return
        }
        states = ((try? await api.projectStates(projectId: projectId)) ?? [])
            .sorted { $0.position < $1.position }
    }

    private func loadParent(_ id: String?) async {
        guard let id else {
            parent = nil
            return
        }
        parent = try? await api.task(id: id)
    }

    private func append(_ newEvents: [RoomEvent]) {
        let last = events.last?.seq ?? 0
        events.append(contentsOf: newEvents.filter { $0.seq > last })
        reconcileOutbox()
    }

    // MARK: - Outbox (ADR 0017)

    /// The comments of the person that the server does not have yet. Nil
    /// until the view knows who is signed in.
    private(set) var outbox: MessageOutbox?
    private var outboxUser: String?

    /// Opens the outbox of the signed-in person in this room.
    func openOutbox(userId: String, root: URL = .applicationSupportDirectory) {
        guard outboxUser != userId else { return }
        outboxUser = userId
        let api = self.api
        let id = taskId
        outbox = MessageOutbox(
            kind: .room, userId: userId, targetId: id, api: api, root: root,
            send: { clientID, text, sessionID in
                try await api.postRoomMessage(taskId: id, id: clientID.uuidString.lowercased(), text: text, sessionID: sessionID)
            },
            receipt: { clientID, sessionID in
                try await api.roomReceipt(taskId: id, id: clientID.uuidString.lowercased(), sessionID: sessionID)
            },
            onAccepted: { [weak self] in await self?.refresh() }
        )
        reconcileOutbox()
    }

    private func reconcileOutbox() {
        guard let outbox, let me = outboxUser else { return }
        outbox.reconcile(sentIDs: events.compactMap { ev in
            ev.type == "message" && ev.payload.str("userId") == me ? ev.payload.str("clientId") : nil
        })
    }

    /// Listens to the change notifications of the room until the calling
    /// task is cancelled (ADR 0017). A reconnect reads the room again,
    /// because a workflow can have moved the task.
    func listen() async {
        let api = self.api
        let id = taskId
        let end = await StreamConnection(
            api: api,
            request: { try await api.roomStreamRequest(taskId: id) },
            resync: { await self.refresh() },
            onEvent: { event, _ in
                if event == "changed" { await self.refresh() }
            }
        ).run()
        if end == .expired { sessionExpired = true }
    }

    // MARK: - Acting

    /// Writes a message in the room through the outbox. Returns whether it started.
    @discardableResult
    func post(_ text: String) -> Bool {
        guard let outbox else { return false }
        return outbox.send(text) != nil
    }

    var isPosting: Bool { outbox?.isSending ?? true }

    func resolve(_ action: RoomResolveAction, verdict: String = "") async {
        guard !isResolving else { return }
        isResolving = true
        defer { isResolving = false }
        await run {
            try await self.api.resolveRoom(taskId: self.taskId, action: action, verdict: verdict)
        }
        await refresh()
    }

    func move(to state: ProjectState, force: Bool = false, closeReason: String? = nil) async {
        do {
            let t = try await self.api.moveTask(id: self.taskId, stateId: state.id, force: force, closeReason: closeReason)
            self.pendingCloseGuard = nil
            self.task = t
            self.onTaskChanged(t)
        } catch APIError.closeBlocked(let msg, let blockers) {
            self.pendingCloseGuard = CloseGuardPrompt(targetState: state, message: msg, blockers: blockers)
            return
        } catch APIError.unauthorized {
            sessionExpired = true
            return
        } catch {
            errorMessage = (error as? APIError)?.errorDescription ?? error.localizedDescription
            return
        }
        await refresh()
    }

    /// Changes fields of the issue, such as its title, priority or assignee.
    func update(_ fields: [String: AnyEncodable]) async {
        guard !fields.isEmpty else { return }
        await run {
            let t = try await self.api.updateTask(id: self.taskId, fields: fields)
            self.task = t
            self.onTaskChanged(t)
        }
        await refresh()
    }

    /// Reads the sub-tasks again, after one was added here.
    func reloadSubTasks() async {
        subTasks = (try? await api.subTasks(parentId: taskId)) ?? subTasks
    }

    func cancelTurn(jobId: String) async {
        await run { try await self.api.cancelTurn(jobId: jobId) }
        await refresh()
    }

    /// Uploads files one after another, as the web app does. It stops at the
    /// first file that fails.
    func upload(_ files: [PickedFile]) async {
        guard !files.isEmpty else { return }
        isUploading = true
        defer { isUploading = false }
        errorMessage = nil
        await run {
            for file in files {
                _ = try await self.api.uploadAttachment(
                    taskId: self.taskId, data: file.data, name: file.name, contentType: file.contentType
                )
            }
        }
        await refresh()
    }

    func deleteFile(_ file: Attachment) async {
        await run { try await self.api.deleteAttachment(id: file.id) }
        await refresh()
    }

    /// Links a pull request by its URL. Returns whether it was linked.
    func linkPullRequest(_ url: String) async -> Bool {
        let trimmed = url.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        var ok = false
        await run {
            _ = try await self.api.linkPullRequest(taskId: self.taskId, url: trimmed)
            ok = true
        }
        await refresh()
        return ok
    }

    func unlinkPullRequest(_ pr: PullRequest) async {
        await run { try await self.api.unlinkPullRequest(id: pr.id) }
        await refresh()
    }

    func answerOwnerAsk(_ answers: [QuestionAnswerInput]) async {
        guard !isResolving else { return }
        isResolving = true
        defer { isResolving = false }
        await run {
            try await self.api.answerOwnerAsk(taskId: self.taskId, answers: answers)
        }
        await refresh()
    }

    func postQuickReply(_ text: String) async {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !isResolving else { return }
        isResolving = true
        defer { isResolving = false }
        let sessionID = api.sessionID
        await run {
            _ = try await self.api.postRoomMessage(
                taskId: self.taskId,
                id: UUID().uuidString.lowercased(),
                text: trimmed,
                sessionID: sessionID
            )
        }
        await refresh()
    }

    @discardableResult
    func replyWorker(questionId: String, answer: String) async -> Bool {
        let trimmed = answer.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !isResolving else { return false }
        isResolving = true
        defer { isResolving = false }
        let sessionID = api.sessionID
        var ok = false
        await run {
            _ = try await self.api.send(
                .POST,
                "/tasks/\(self.taskId)/room/reply-worker",
                body: WorkerReplyRequest(answer: trimmed, questionId: questionId),
                sessionID: sessionID,
                as: WorkerReplyResponse.self
            )
            ok = true
        }
        if ok { await refresh() }
        return ok
    }

    func turnMessages(jobId: String) async -> [TaskMessage] {
        var list: [TaskMessage] = []
        await run { list = try await self.api.turnMessages(jobId: jobId) }
        return list
    }

    func fileContent(_ file: Attachment) async -> Data? {
        try? await api.attachmentContent(id: file.id)
    }

    // MARK: - Derived state

    /// The line of the task's state in a project with a state table.
    var line: ProjectState? {
        guard states.hasHandlers else { return nil }
        return states.state(task?.stateId)
    }

    /// The state after the task's state, in the order of the project.
    var nextState: ProjectState? {
        guard let index = states.firstIndex(where: { $0.id == task?.stateId }), index + 1 < states.count else {
            return nil
        }
        return states[index + 1]
    }

    /// The job of the turn that runs now, of a handler or of the owner.
    func isLive(jobId: String) -> Bool {
        guard !jobId.isEmpty, let room else { return false }
        if room.run?.waitKind == "turn", room.run?.jobId == jobId { return true }
        if let owner = room.owner, owner.working, owner.jobId == jobId { return true }
        return false
    }

    func role(_ key: String) -> RoomRole? {
        room?.roles.first { $0.role == key }
    }

    func steer(text: String, interrupt: Bool = false, role: String? = nil, reopen: Bool = false) async -> Bool {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return false }
        var ok = false
        await run {
            try await api.steerRoom(taskId: taskId, text: trimmed, interrupt: interrupt, role: role, reopen: reopen)
            ok = true
        }
        if ok { await refresh() }
        return ok
    }

    // MARK: - Errors

    private func run(_ block: () async throws -> Void) async {
        do {
            try await block()
        } catch APIError.unauthorized {
            sessionExpired = true
        } catch is CancellationError {
            return
        } catch {
            errorMessage = (error as? APIError)?.errorDescription ?? error.localizedDescription
        }
    }
}
