import Foundation
import Observation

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
    var isPosting = false
    var isResolving = false
    var isUploading = false
    var errorMessage: String?
    var sessionExpired = false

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
    }

    /// Listens to the change notifications of the room until the calling
    /// task is cancelled. A lost connection is opened again after a pause.
    func listen() async {
        while !_Concurrency.Task.isCancelled {
            do {
                let streamLogin = api.loginID
                let request = try await api.roomStreamRequest(taskId: taskId)
                let (bytes, response) = try await URLSession.shared.bytes(for: request)
                if let http = response as? HTTPURLResponse, http.statusCode == 401 {
                    await api.reportStreamExpiry(loginID: streamLogin)
                    sessionExpired = true
                    return
                }
                var event = ""
                for try await line in bytes.lines {
                    if _Concurrency.Task.isCancelled { return }
                    if line.hasPrefix("event:") {
                        event = line.dropFirst("event:".count).trimmingCharacters(in: .whitespaces)
                    } else if line.hasPrefix("data:") {
                        // The lines iterator drops the empty line that ends an
                        // event, so an event ends at its data.
                        if event == "changed" { await refresh() }
                        event = ""
                    }
                }
            } catch {
                if _Concurrency.Task.isCancelled { return }
            }
            // Read again what changed while the stream was closed.
            try? await _Concurrency.Task.sleep(for: .seconds(3))
            if _Concurrency.Task.isCancelled { return }
            await refresh()
        }
    }

    // MARK: - Acting

    /// Writes a message in the room. Returns whether it was sent.
    func post(_ text: String) async -> Bool {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !isPosting else { return false }
        isPosting = true
        defer { isPosting = false }
        var ok = false
        await run {
            try await self.api.postRoomMessage(taskId: self.taskId, text: trimmed)
            ok = true
        }
        await refresh()
        return ok
    }

    func resolve(_ action: RoomResolveAction, verdict: String = "") async {
        guard !isResolving else { return }
        isResolving = true
        defer { isResolving = false }
        await run {
            try await self.api.resolveRoom(taskId: self.taskId, action: action, verdict: verdict)
        }
        await refresh()
    }

    func move(to state: ProjectState) async {
        await run {
            let t = try await self.api.moveTask(id: self.taskId, stateId: state.id)
            self.task = t
            self.onTaskChanged(t)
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

    // MARK: - Errors

    private func run(_ block: () async throws -> Void) async {
        do {
            try await block()
        } catch APIError.unauthorized {
            sessionExpired = true
        } catch {
            errorMessage = (error as? APIError)?.errorDescription ?? error.localizedDescription
        }
    }
}
