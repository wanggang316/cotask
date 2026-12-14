import Foundation
import Observation

/// The chat sessions of the user and the agents that a chat can talk to.
@MainActor
@Observable
final class ChatStore {
    var sessions: [ChatSession] = []
    var agents: [Agent] = []
    var isLoading = false
    var errorMessage: String?
    var sessionExpired = false

    private let api: APIClient

    init(api: APIClient = .shared) {
        self.api = api
    }

    func load() async {
        isLoading = true
        defer { isLoading = false }
        let api = self.api
        await run {
            async let sessions = api.chatSessions()
            async let agents = api.agents()
            self.sessions = try await sessions
            self.agents = try await agents
        }
    }

    func reloadSessions() async {
        await run { self.sessions = try await self.api.chatSessions() }
    }

    /// The agents of the user: a chat talks only to an agent of the user.
    func ownAgents(userId: String?) -> [Agent] {
        agents.filter { $0.ownerId == userId && !$0.isArchived }
    }

    func agent(_ id: String) -> Agent? {
        agents.first { $0.id == id }
    }

    func create(agentId: String, title: String) async -> ChatSession? {
        var created: ChatSession?
        await run {
            let session = try await self.api.createChatSession(agentId: agentId, title: title)
            self.sessions.insert(session, at: 0)
            created = session
        }
        return created
    }

    /// Starts a chat with the agent: makes the session, titled by the first
    /// message, and sends that message.
    func start(agentId: String, message: String) async -> ChatSession? {
        let content = message.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !content.isEmpty else { return nil }
        var started: ChatSession?
        await run {
            let session = try await self.api.createChatSession(agentId: agentId, title: Self.title(for: content))
            self.sessions.insert(session, at: 0)
            _ = try await self.api.sendChatMessage(sessionId: session.id, content: content)
            started = session
        }
        return started
    }

    /// The title of a chat: the first line of its first message, cut short.
    static func title(for message: String) -> String {
        let line = message.split(whereSeparator: \.isNewline).first.map(String.init) ?? message
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        return trimmed.count > 60 ? String(trimmed.prefix(60)) + "…" : trimmed
    }

    func rename(_ session: ChatSession, to title: String) async {
        await run {
            let updated = try await self.api.renameChatSession(id: session.id, title: title)
            if let i = self.sessions.firstIndex(where: { $0.id == updated.id }) { self.sessions[i] = updated }
        }
    }

    func delete(_ session: ChatSession) async {
        await run {
            try await self.api.deleteChatSession(id: session.id)
            self.sessions.removeAll { $0.id == session.id }
        }
    }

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

/// One open conversation: its messages, the task that answers now, and the
/// live work of that task. It follows the stream of the session.
@MainActor
@Observable
final class ChatSessionStore {
    let sessionId: String

    var messages: [ChatMessage] = []
    var pending: PendingTask = .none
    /// The work of the pending task, as it streams.
    var live: [TaskMessage] = []
    var isLoading = true
    var isSending = false
    var errorMessage: String?
    var sessionExpired = false

    private let api: APIClient
    private let decoder = JSONDecoder()

    init(sessionId: String, api: APIClient = .shared) {
        self.sessionId = sessionId
        self.api = api
    }

    func load() async {
        let api = self.api
        let id = sessionId
        await run {
            async let messages = api.chatMessages(sessionId: id)
            async let pending = api.pendingTask(sessionId: id)
            self.messages = try await messages
            self.pending = (try? await pending) ?? .none
        }
        if let taskId = pending.taskId, pending.isRunning {
            live = (try? await api.turnMessages(jobId: taskId)) ?? []
        }
        isLoading = false
        try? await api.markChatRead(sessionId: id)
    }

    func send(_ text: String) async -> Bool {
        let content = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !content.isEmpty, !isSending else { return false }
        isSending = true
        defer { isSending = false }
        let optimistic = ChatMessage(
            id: "optimistic-\(UUID().uuidString)", chatSessionId: sessionId, role: "user",
            content: content, createdAt: ISO8601DateFormatter().string(from: Date())
        )
        messages.append(optimistic)
        do {
            let res = try await api.sendChatMessage(sessionId: sessionId, content: content)
            live = []
            pending = PendingTask(taskId: res.taskId, status: "running", createdAt: res.createdAt)
            return true
        } catch APIError.unauthorized {
            sessionExpired = true
        } catch {
            errorMessage = (error as? APIError)?.errorDescription ?? error.localizedDescription
        }
        messages.removeAll { $0.id == optimistic.id }
        return false
    }

    func cancel() async {
        guard let taskId = pending.taskId else { return }
        await run { try await self.api.cancelTurn(jobId: taskId) }
        pending = .none
        await reloadMessages()
    }

    private func reloadMessages() async {
        await run { self.messages = try await self.api.chatMessages(sessionId: self.sessionId) }
        try? await api.markChatRead(sessionId: sessionId)
    }

    /// Follows the stream of the session until the calling task is cancelled.
    func listen() async {
        while !_Concurrency.Task.isCancelled {
            do {
                let streamLogin = api.loginID
                let request = try await api.chatStreamRequest(sessionId: sessionId)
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
                        let data = Data(line.dropFirst("data:".count).trimmingCharacters(in: .whitespaces).utf8)
                        await handle(event: event, data: data)
                        event = ""
                    }
                }
            } catch {
                if _Concurrency.Task.isCancelled { return }
            }
            try? await _Concurrency.Task.sleep(for: .seconds(3))
            if _Concurrency.Task.isCancelled { return }
            await load()
        }
    }

    private struct StreamTask: Decodable {
        let taskId: String?
        let status: String?
    }

    private func handle(event: String, data: Data) async {
        switch event {
        case "task_message":
            guard let msg = try? decoder.decode(TaskMessage.self, from: data), !msg.taskId.isEmpty else { return }
            if pending.taskId == nil || pending.taskId == msg.taskId {
                if pending.taskId == nil { pending = PendingTask(taskId: msg.taskId, status: "running", createdAt: nil) }
                if let i = live.firstIndex(where: { $0.seq == msg.seq }) {
                    live[i] = msg
                } else {
                    live.append(msg)
                    live.sort { $0.seq < $1.seq }
                }
            }
        case "status":
            if let s = try? decoder.decode(StreamTask.self, from: data) {
                if s.taskId != pending.taskId { live = [] }
                pending = PendingTask(taskId: s.taskId, status: s.status, createdAt: pending.createdAt)
            }
        case "done":
            pending = .none
            live = []
            await reloadMessages()
        case "error":
            let s = try? decoder.decode(StreamTask.self, from: data)
            pending = PendingTask(taskId: s?.taskId ?? pending.taskId, status: "failed", createdAt: nil)
            await reloadMessages()
        default:
            break
        }
    }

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
