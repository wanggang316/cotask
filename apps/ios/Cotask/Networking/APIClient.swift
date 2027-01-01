import Foundation
import Observation
import os

/// The backend base URL of the build: `CotaskAPIBaseURL` in Info.plist, which
/// `COTASK_API_BASE_URL` of Config/Cotask.xcconfig sets. A Debug build uses
/// the Go server on the host; a Release build uses production.
let apiBaseURL: String = {
    if let url = Bundle.main.object(forInfoDictionaryKey: "CotaskAPIBaseURL") as? String,
       !url.isEmpty, !url.contains("$(") {
        return url.hasSuffix("/") ? String(url.dropLast()) : url
    }
    #if DEBUG
    return "http://localhost:8080/api"
    #else
    return "https://cotask.gumpw.com/api"
    #endif
}()

/// Typed transport / API errors surfaced to the UI.
enum APIError: Error, LocalizedError, Equatable {
    case offline(String)
    case invalidURL
    case network(String)
    case decoding(String)
    case unauthorized           // The auth gate consumes expiry for the current login.
    case forbidden(String)      // 403
    case closeBlocked(String, [String]) // 409 close guard with open blockers
    case server(Int, String)    // any other non-2xx with server message
    case unknown

    var errorDescription: String? {
        switch self {
        case .invalidURL: return "Invalid URL."
        case .network(let m), .offline(let m): return m
        case .decoding(let m): return "Failed to read server response. \(m)"
        case .unauthorized: return "Your session expired. Please sign in again."
        case .forbidden(let m): return m
        case .closeBlocked(let m, let blockers):
            return blockers.isEmpty ? m : "\(m)\n" + blockers.joined(separator: "\n")
        case .server(_, let m): return m
        case .unknown: return "Something went wrong."
        }
    }
}

/// Server error envelope: `{ "error": string, "blockers"?: [string] }`.
private struct ErrorEnvelope: Decodable {
    let error: String
    let blockers: [String]?
}

/// Request body for moving a task to another state, with optional close-guard override.
struct TaskMovePayload: Encodable, Equatable {
    let stateId: String
    let force: Bool?
    let closeReason: String?

    init(stateId: String, force: Bool = false, closeReason: String? = nil) {
        self.stateId = stateId
        self.force = force ? true : nil
        let trimmed = closeReason?.trimmingCharacters(in: .whitespacesAndNewlines)
        self.closeReason = (trimmed?.isEmpty == false) ? trimmed : nil
    }
}

/// A message of a person in the channel of a project.
private struct ChannelMessageBody: Encodable {
    struct Reference: Encodable {
        let projectId: String
        let seq: Int
        let part: Int?
    }

    let replyTo: Reference?
    let text: String
    let fileIds: [String]?
    let chatId: String?
}

/// Centralized async networking against the cotask REST API.
///
/// The client is an `actor` so the auth token is mutated and read in a
/// data-race-free way. On a 401 for the current login it surfaces
/// `.unauthorized` and clears the stored token so the auth gate can react.
actor APIClient: Observable {
    static let shared = APIClient()

    private let baseURL: String
    private let session: URLSession
    private let tokenStore: TokenStore.Type?
    // Send captures this value synchronously before the first suspension.
    // Only the API actor changes it. Switching back must not revive an old attempt.
    private nonisolated let generation = OSAllocatedUnfairLock(initialState: (session: UUID(), login: UUID()))
    nonisolated var sessionID: UUID { generation.withLock { $0.session } }

    // Only an explicit login or logout supersedes outstanding reads.
    nonisolated var loginID: UUID { generation.withLock { $0.login } }

    // The auth gate must see expiry even if a background read ignores its error.
    // Only this actor writes the flag. SwiftUI reads it synchronously.
    private nonisolated let observation = ObservationRegistrar()
    private nonisolated let expired = OSAllocatedUnfairLock(initialState: false)
    nonisolated var loginExpired: Bool {
        observation.access(self, keyPath: \.loginExpired)
        return expired.withLock { $0 }
    }

    private func setLoginExpired(_ value: Bool) {
        observation.withMutation(of: self, keyPath: \.loginExpired) {
            expired.withLock { $0 = value }
        }
    }

    private var token: String? {
        didSet { generation.withLock { $0.session = UUID() } }
    }
    /// The id of the selected team. Team-scoped routes need it.
    private var teamID: String? {
        didSet {
            if teamID != oldValue { generation.withLock { $0.session = UUID() } }
        }
    }

    private let decoder: JSONDecoder = {
        // All timestamps are decoded as String in the models, so no date
        // strategy is required here. Keys already match the JSON exactly.
        JSONDecoder()
    }()

    private let encoder: JSONEncoder = {
        let e = JSONEncoder()
        return e
    }()

    init(baseURL: String = apiBaseURL, session: URLSession = .shared, tokenStore: TokenStore.Type? = TokenStore.self) {
        self.baseURL = baseURL
        self.session = session
        self.tokenStore = tokenStore
        self.token = tokenStore?.load()
    }

    // MARK: - Token management

    func setToken(_ token: String?) {
        generation.withLock { $0.login = UUID() }
        setLoginExpired(false)
        self.token = token
        if let token {
            tokenStore?.save(token)
        } else {
            tokenStore?.clear()
        }
    }

    var hasToken: Bool { token != nil }

    /// A delayed catch can run after the auth gate already signed out the user.
    /// Claim the pending expiry and clear the team in one actor turn.
    func consumeLoginExpiry() -> UUID? {
        guard loginExpired else { return nil }
        setToken(nil)
        teamID = nil
        return loginID
    }

    /// Stream responses bypass perform. Keep their existing expiry signal
    /// separate from delayed REST errors delivered to the same stores.
    func reportStreamExpiry(loginID: UUID) {
        guard loginID == self.loginID else { return }
        setLoginExpired(true)
    }

    /// Sets the team that all requests send in the team header.
    func setTeam(_ id: String?) {
        self.teamID = id
    }

    // MARK: - Request building

    enum Method: String { case GET, POST, PATCH, PUT, DELETE }

    private func makeRequest(
        _ method: Method,
        _ path: String,
        query: [URLQueryItem]? = nil,
        body: Data? = nil
    ) throws -> URLRequest {
        guard var components = URLComponents(string: baseURL + path) else {
            throw APIError.invalidURL
        }
        if let query, !query.isEmpty { components.queryItems = query }
        guard let url = components.url else { throw APIError.invalidURL }

        var request = URLRequest(url: url)
        request.httpMethod = method.rawValue
        request.timeoutInterval = 30
        if let token {
            request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        }
        // User routes ignore the header, so it is safe to send it always.
        if let teamID {
            request.setValue(teamID, forHTTPHeaderField: "X-Cotask-Team")
        }
        if let body {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = body
        }
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        return request
    }

    private func checkSession(_ expected: UUID?) throws {
        guard let expected else { return }
        guard expected == sessionID else { throw CancellationError() }
        // A new attempt can capture the generation created when a 401 cleared the token.
        guard token != nil else { throw APIError.unauthorized }
    }

    /// Performs the request, validates the status code and returns the body data.
    private func perform(_ request: URLRequest, sessionID: UUID? = nil) async throws -> Data {
        try checkSession(sessionID)
        let requestLoginID = loginID
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch let error as URLError where error.code == .notConnectedToInternet {
            throw APIError.offline(error.localizedDescription)
        } catch {
            throw APIError.network(error.localizedDescription)
        }
        guard let http = response as? HTTPURLResponse else { throw APIError.unknown }

        // A sibling 401 or a team change invalidates writes, but not the login's expiry signal.
        if http.statusCode == 401 {
            guard requestLoginID == loginID else { throw CancellationError() }
            let hadToken = token != nil
            token = nil
            tokenStore?.clear()
            if hadToken { setLoginExpired(true) }
            throw APIError.unauthorized
        }

        try checkSession(sessionID)
        switch http.statusCode {
        case 200...299:
            return data
        case 403:
            throw APIError.forbidden(serverMessage(data) ?? "Forbidden.")
        case 409:
            if let env = try? decoder.decode(ErrorEnvelope.self, from: data),
               let blockers = env.blockers, !blockers.isEmpty {
                throw APIError.closeBlocked(env.error, blockers)
            }
            throw APIError.server(409, serverMessage(data) ?? "Conflict.")
        default:
            throw APIError.server(http.statusCode, serverMessage(data) ?? "Request failed (\(http.statusCode)).")
        }
    }

    private func serverMessage(_ data: Data) -> String? {
        (try? decoder.decode(ErrorEnvelope.self, from: data))?.error
    }

    private func decode<T: Decodable>(_ type: T.Type, from data: Data) throws -> T {
        do {
            return try decoder.decode(T.self, from: data)
        } catch {
            throw APIError.decoding(String(describing: error))
        }
    }

    func send<T: Decodable>(
        _ method: Method,
        _ path: String,
        query: [URLQueryItem]? = nil,
        body: Encodable? = nil,
        sessionID: UUID? = nil,
        as type: T.Type
    ) async throws -> T {
        try checkSession(sessionID)
        let request = try makeRequest(method, path, query: query, body: encode(body))
        let data = try await perform(request, sessionID: sessionID)
        return try decode(T.self, from: data)
    }

    func sendNoContent(
        _ method: Method,
        _ path: String,
        body: Encodable? = nil
    ) async throws {
        _ = try await perform(makeRequest(method, path, body: encode(body)))
    }

    private func encode(_ body: Encodable?) -> Data? {
        guard let body else { return nil }
        return try? encoder.encode(AnyEncodable(body))
    }

    // MARK: - Health & auth

    func health() async throws {
        _ = try await perform(makeRequest(.GET, "/health"))
    }

    func authStatus() async throws -> AuthStatus {
        try await send(.GET, "/auth/status", as: AuthStatus.self)
    }

    func register(email: String, password: String, name: String) async throws -> AuthResponse {
        let body = RegisterRequest(email: email, password: password, name: name)
        let resp = try await send(.POST, "/auth/register", body: body, as: AuthResponse.self)
        setToken(resp.token)
        return resp
    }

    func login(email: String, password: String) async throws -> AuthResponse {
        let body = LoginRequest(email: email, password: password)
        let resp = try await send(.POST, "/auth/login", body: body, as: AuthResponse.self)
        setToken(resp.token)
        return resp
    }

    /// Nil when Google sign-in is off on the server.
    func googleConfig() async throws -> GoogleConfig? {
        do {
            return try await send(.GET, "/auth/google/config", as: GoogleConfig.self)
        } catch APIError.server(404, _) {
            return nil
        }
    }

    /// Signs in with a Google ID token. A new person signs up under the
    /// sign-up policy of the server.
    func googleSignIn(idToken: String) async throws -> AuthResponse {
        let body = GoogleSignInRequest(idToken: idToken)
        let resp = try await send(.POST, "/auth/google", body: body, as: AuthResponse.self)
        setToken(resp.token)
        return resp
    }

    func me() async throws -> User {
        try await send(.GET, "/auth/me", as: User.self)
    }

    func teams() async throws -> [Team] {
        try await send(.GET, "/teams", as: [Team].self)
    }

    func users() async throws -> [User] {
        try await send(.GET, "/users", as: [User].self)
    }

    // MARK: - Projects

    func projects(includeArchived: Bool = true) async throws -> [Project] {
        let query = includeArchived ? [URLQueryItem(name: "includeArchived", value: "true")] : nil
        return try await send(.GET, "/projects", query: query, as: [Project].self)
    }

    func createProject(_ req: ProjectCreateRequest) async throws -> Project {
        try await send(.POST, "/projects", body: req, as: Project.self)
    }

    func deleteProject(id: String) async throws {
        try await sendNoContent(.DELETE, "/projects/\(id)")
    }

    func updateProject(id: String, fields: [String: AnyEncodable]) async throws -> Project {
        let data = try await perform(
            makeRequest(.PATCH, "/projects/\(id)", body: try? encoder.encode(fields))
        )
        return try decode(Project.self, from: data)
    }

    // MARK: - Tasks

    func tasks(filter: TaskQuery, sessionID: UUID? = nil) async throws -> [Task] {
        try await send(.GET, "/tasks", query: filter.queryItems, sessionID: sessionID, as: [Task].self)
    }

    func task(id: String) async throws -> Task {
        try await send(.GET, "/tasks/\(id)", as: Task.self)
    }

    func createTask(_ req: TaskCreateRequest, sessionID: UUID) async throws -> Task {
        try await send(.POST, "/tasks", body: req, sessionID: sessionID, as: Task.self)
    }

    /// PATCH a task with a presence map. Only included keys are updated.
    func updateTask(id: String, fields: [String: AnyEncodable]) async throws -> Task {
        let body = try encoder.encode(fields)
        let data = try await perform(makeRequest(.PATCH, "/tasks/\(id)", body: body))
        return try decode(Task.self, from: data)
    }

    func deleteTask(id: String) async throws {
        try await sendNoContent(.DELETE, "/tasks/\(id)")
    }

    // MARK: - Labels

    func labels() async throws -> [Label] {
        try await send(.GET, "/labels", as: [Label].self)
    }

    // MARK: - Project states

    func projectStates(projectId: String) async throws -> [ProjectState] {
        try await send(.GET, "/projects/\(projectId)/states", as: [ProjectState].self)
    }

    /// Moves a task to a state of its project, optionally forcing past close-guard blockers.
    func moveTask(id: String, stateId: String, force: Bool = false, closeReason: String? = nil) async throws -> Task {
        let body = TaskMovePayload(stateId: stateId, force: force, closeReason: closeReason)
        return try await send(.PATCH, "/tasks/\(id)", body: body, as: Task.self)
    }

    /// The sub-tasks of a task.
    func subTasks(parentId: String) async throws -> [Task] {
        try await send(.GET, "/tasks", query: [URLQueryItem(name: "parentId", value: parentId)], as: [Task].self)
    }

    // MARK: - Rooms

    func room(taskId: String) async throws -> Room {
        try await send(.GET, "/tasks/\(taskId)/room", as: Room.self)
    }

    func roomEvents(taskId: String, after: Int = 0) async throws -> [RoomEvent] {
        try await send(
            .GET, "/tasks/\(taskId)/room/events",
            query: [URLQueryItem(name: "after", value: String(after))],
            as: [RoomEvent].self
        )
    }

    func postRoomMessage(taskId: String, text: String) async throws {
        try await sendNoContent(.POST, "/tasks/\(taskId)/room/messages", body: ["text": text])
    }

    private struct RoomReceipt: Decodable {
        let accepted: Bool
        let event: RoomEvent?
    }

    /// Writes a message in a room once per client id (ADR 0017).
    func postRoomMessage(taskId: String, id: String, text: String, sessionID: UUID) async throws {
        let r = try await send(
            .POST, "/tasks/\(taskId)/room/messages/\(id)", body: ["text": text], sessionID: sessionID, as: RoomReceipt.self
        )
        guard r.accepted, r.event?.payload.str("clientId") == id else { throw APIError.unknown }
    }

    /// Whether the room has the message of the user with a client id.
    func roomReceipt(taskId: String, id: String, sessionID: UUID) async throws -> Bool {
        let r = try await send(.GET, "/tasks/\(taskId)/room/messages/\(id)", sessionID: sessionID, as: RoomReceipt.self)
        guard r.accepted == (r.event != nil) else { throw APIError.unknown }
        return r.accepted
    }

    func resolveRoom(taskId: String, action: RoomResolveAction, verdict: String = "") async throws {
        try await sendNoContent(
            .POST, "/tasks/\(taskId)/room/resolve",
            body: ["action": action.rawValue, "verdict": verdict]
        )
    }

    func answerOwnerAsk(taskId: String, answers: [QuestionAnswerInput]) async throws {
        struct Body: Encodable { let answers: [QuestionAnswerInput] }
        struct Resp: Decodable { let allAnswered: Bool }
        _ = try await send(.POST, "/tasks/\(taskId)/room/answer", body: Body(answers: answers), as: Resp.self)
    }

    func answerBotAsk(projectId: String, answers: [QuestionAnswerInput], chatId: String? = nil) async throws {
        struct Body: Encodable { let answers: [QuestionAnswerInput]; let chatId: String? }
        struct Resp: Decodable { let allAnswered: Bool }
        _ = try await send(.POST, "/projects/\(projectId)/channel/answer", body: Body(answers: answers, chatId: chatId), as: Resp.self)
    }

    func steerRoom(taskId: String, text: String, interrupt: Bool = false, role: String? = nil, reopen: Bool = false) async throws {
        struct Body: Encodable { let text: String; let interrupt: Bool; let role: String?; let reopen: Bool }
        struct Resp: Decodable { let status: String }
        _ = try await send(.POST, "/tasks/\(taskId)/room/steer", body: Body(text: text, interrupt: interrupt, role: role, reopen: reopen), as: Resp.self)
    }

    func replyWorker(taskId: String, answer: String) async throws {
        struct Body: Encodable { let answer: String }
        struct Resp: Decodable { let status: String }
        _ = try await send(.POST, "/tasks/\(taskId)/room/reply-worker", body: Body(answer: answer), as: Resp.self)
    }

    // MARK: - The bot and the channel of a project

    func projectBot(projectId: String, chatId: String? = nil) async throws -> ProjectBot {
        let query = chatId.flatMap { $0.isEmpty ? nil : [URLQueryItem(name: "chatId", value: $0)] }
        return try await send(.GET, "/projects/\(projectId)/bot", query: query, as: ProjectBot.self)
    }

    /// The output of the running turn of the bot so far, for the loading bubble.
    func botOutput(projectId: String, chatId: String? = nil) async throws -> BotOutput {
        let query = chatId.flatMap { $0.isEmpty ? nil : [URLQueryItem(name: "chatId", value: $0)] }
        return try await send(.GET, "/projects/\(projectId)/bot/output", query: query, as: BotOutput.self)
    }

    func stopBot(projectId: String, jobId: String, chatId: String? = nil) async throws {
        struct Body: Encodable { let jobId: String; let chatId: String? }
        try await sendNoContent(.POST, "/projects/\(projectId)/bot/stop", body: Body(jobId: jobId, chatId: chatId))
    }

    /// The newest events of the channel of a project, oldest first.
    func channelEvents(projectId: String, chatId: String? = nil) async throws -> [ChannelEvent] {
        let query = chatId.flatMap { $0.isEmpty ? nil : [URLQueryItem(name: "chatId", value: $0)] }
        return try await send(.GET, "/projects/\(projectId)/channel", query: query, as: [ChannelEvent].self)
    }

    private struct Receipt: Decodable {
        let accepted: Bool
        let event: ChannelEvent?
    }

    func channelReceipt(projectId: String, id: UUID, chatId: String? = nil, sessionID: UUID) async throws -> ChannelEvent? {
        let query = chatId.flatMap { $0.isEmpty ? nil : [URLQueryItem(name: "chatId", value: $0)] }
        let receipt = try await send(.GET, "/projects/\(projectId)/channel/messages/\(id)", query: query, sessionID: sessionID, as: Receipt.self)
        guard receipt.accepted == (receipt.event != nil) else { throw APIError.unknown }
        return receipt.event
    }

    func postChannelMessage(projectId: String, id: UUID, text: String, fileIds: [String], replyTo: Int?, replyPart: Int?, chatId: String? = nil, sessionID: UUID) async throws -> ChannelEvent {
        let receipt = try await send(
            .POST, "/projects/\(projectId)/channel/messages/\(id)",
            body: ChannelMessageBody(
                replyTo: replyTo.map { .init(projectId: projectId, seq: $0, part: replyPart) },
                text: text, fileIds: fileIds.isEmpty ? nil : fileIds, chatId: chatId
            ),
            sessionID: sessionID, as: Receipt.self
        )
        guard receipt.accepted, let event = receipt.event else { throw APIError.unknown }
        return event
    }

    /// Uploads a file for a message of the channel of a project.
    func uploadChannelFile(projectId: String, data: Data, name: String, contentType: String, sessionID: UUID) async throws -> Attachment {
        try await uploadFile(path: "/projects/\(projectId)/channel/files", data: data, name: name, contentType: contentType, sessionID: sessionID)
    }

    func chooseDestination(projectId: String, seq: Int, part: Int, target: String) async throws {
        struct Choice: Encodable {
            let sourceSeq: Int
            let part: Int
            let target: String
        }
        try await sendNoContent(.POST, "/projects/\(projectId)/channel/routes",
                                body: Choice(sourceSeq: seq, part: part, target: target))
    }

    /// Applies a proposal of the bot with the role of the caller, an owner or an admin.
    func applyProposal(projectId: String, seq: Int) async throws {
        try await sendNoContent(.POST, "/projects/\(projectId)/channel/proposals/\(seq)/apply")
    }

    func dismissProposal(projectId: String, seq: Int) async throws {
        try await sendNoContent(.POST, "/projects/\(projectId)/channel/proposals/\(seq)/dismiss")
    }

    func botCharter(projectId: String) async throws -> BotCharter {
        try await send(.GET, "/projects/\(projectId)/bot/charter", as: BotCharter.self)
    }

    func updateBotCharter(projectId: String, purpose: String, howIWork: String, neverRules: String) async throws -> BotCharter {
        struct Body: Encodable { let purpose: String; let howIWork: String; let neverRules: String }
        return try await send(.PATCH, "/projects/\(projectId)/bot/charter",
                              body: Body(purpose: purpose, howIWork: howIWork, neverRules: neverRules),
                              as: BotCharter.self)
    }

    func botMemory(projectId: String) async throws -> BotMemorySnapshot {
        try await send(.GET, "/projects/\(projectId)/bot/memory", as: BotMemorySnapshot.self)
    }

    func addBotMemoryFact(projectId: String, content: String) async throws -> BotMemoryFact {
        try await send(.POST, "/projects/\(projectId)/bot/memory/facts", body: ["content": content], as: BotMemoryFact.self)
    }

    func forgetBotMemoryFact(projectId: String, factId: String) async throws {
        try await sendNoContent(.DELETE, "/projects/\(projectId)/bot/memory/facts/\(factId)")
    }

    func botMemoryTopic(projectId: String, slug: String) async throws -> BotMemoryTopic {
        try await send(.GET, "/projects/\(projectId)/bot/memory/topics/\(slug)", as: BotMemoryTopic.self)
    }

    func botSettings(projectId: String) async throws -> BotSettings {
        try await send(.GET, "/projects/\(projectId)/bot/settings", as: BotSettings.self)
    }

    func updateBotSettings(
        projectId: String,
        codeWorkMode: String,
        askMode: String,
        defaultModel: String,
        defaultThinkingLevel: String
    ) async throws -> BotSettings {
        struct Body: Encodable {
            let codeWorkMode: String
            let askMode: String
            let defaultModel: String
            let defaultThinkingLevel: String
        }
        return try await send(
            .PATCH, "/projects/\(projectId)/bot/settings",
            body: Body(
                codeWorkMode: codeWorkMode,
                askMode: askMode,
                defaultModel: defaultModel,
                defaultThinkingLevel: defaultThinkingLevel
            ),
            as: BotSettings.self
        )
    }

    func botWork(projectId: String, includeAll: Bool = false) async throws -> [BotWorkItem] {
        let query = includeAll ? [URLQueryItem(name: "all", value: "true")] : nil
        return try await send(.GET, "/projects/\(projectId)/bot/work", query: query, as: [BotWorkItem].self)
    }

    func forgetBotWork(projectId: String, chatId: String? = nil) async throws {
        struct Body: Encodable { let chatId: String? }
        try await sendNoContent(.POST, "/projects/\(projectId)/bot/work/forget", body: Body(chatId: chatId))
    }

    func botChats(projectId: String, status: String = "all") async throws -> [BotChat] {
        try await send(.GET, "/projects/\(projectId)/bot/chats", query: [URLQueryItem(name: "status", value: status)], as: [BotChat].self)
    }

    func createBotChat(projectId: String, title: String) async throws -> BotChat {
        try await send(.POST, "/projects/\(projectId)/bot/chats", body: ["title": title], as: BotChat.self)
    }

    func closeBotChat(projectId: String, chatId: String) async throws -> BotChat {
        try await send(.POST, "/projects/\(projectId)/bot/chats/\(chatId)/close", as: BotChat.self)
    }

    func openBotChat(projectId: String, chatId: String) async throws -> BotChat {
        try await send(.POST, "/projects/\(projectId)/bot/chats/\(chatId)/open", as: BotChat.self)
    }

    func newBotChat(projectId: String, chatId: String? = nil) async throws {
        struct Body: Encodable { let chatId: String? }
        try await sendNoContent(.POST, "/projects/\(projectId)/bot/new-chat", body: Body(chatId: chatId))
    }

    func lookAround(projectId: String) async throws -> LookAroundSettings {
        try await send(.GET, "/projects/\(projectId)/bot/look-around", as: LookAroundSettings.self)
    }

    func updateLookAround(projectId: String, enabled: Bool, intervalMin: Int, focus: String) async throws -> LookAroundSettings {
        struct Body: Encodable { let enabled: Bool; let intervalMin: Int; let focus: String }
        return try await send(.PATCH, "/projects/\(projectId)/bot/look-around",
                              body: Body(enabled: enabled, intervalMin: intervalMin, focus: focus),
                              as: LookAroundSettings.self)
    }

    func runLookAround(projectId: String) async throws {
        struct Resp: Decodable { let status: String }
        _ = try await send(.POST, "/projects/\(projectId)/bot/look-around/run", body: [String: String](), as: Resp.self)
    }

    func botSuggestions(projectId: String, status: String = "open") async throws -> [BotSuggestion] {
        try await send(.GET, "/projects/\(projectId)/bot/suggestions", query: [URLQueryItem(name: "status", value: status)], as: [BotSuggestion].self)
    }

    func acceptBotSuggestion(projectId: String, suggestionId: String) async throws {
        struct Resp: Decodable { let suggestion: BotSuggestion }
        _ = try await send(.POST, "/projects/\(projectId)/bot/suggestions/\(suggestionId)/accept", as: Resp.self)
    }

    func dismissBotSuggestion(projectId: String, suggestionId: String) async throws -> BotSuggestion {
        try await send(.POST, "/projects/\(projectId)/bot/suggestions/\(suggestionId)/dismiss", as: BotSuggestion.self)
    }

    func snoozeBotSuggestion(projectId: String, suggestionId: String, days: Int = 7) async throws -> BotSuggestion {
        try await send(.POST, "/projects/\(projectId)/bot/suggestions/\(suggestionId)/snooze", body: ["days": days], as: BotSuggestion.self)
    }

    func teamBots() async throws -> [TeamBot] {
        try await send(.GET, "/bots", as: [TeamBot].self)
    }

    func agentMail(projectId: String? = nil) async throws -> [AgentMail] {
        let query = projectId.map { [URLQueryItem(name: "projectId", value: $0)] }
        return try await send(.GET, "/mail", query: query, as: [AgentMail].self)
    }

    /// Opens a stream on the session of the client, so a test can answer it.
    func streamBytes(for request: URLRequest) async throws -> (URLSession.AsyncBytes, URLResponse) {
        try await session.bytes(for: request)
    }

    /// The request of the stream of changes to the projects of the team.
    func projectsStreamRequest() throws -> URLRequest {
        var request = try makeRequest(.GET, "/projects/stream")
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        request.timeoutInterval = 3600
        return request
    }

    /// The request of the change notifications of a channel (server-sent events).
    func channelStreamRequest(projectId: String) throws -> URLRequest {
        var request = try makeRequest(.GET, "/projects/\(projectId)/channel/stream")
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        request.timeoutInterval = 3600
        return request
    }

    /// The request of the change notifications of a room (server-sent events).
    func roomStreamRequest(taskId: String) throws -> URLRequest {
        var request = try makeRequest(.GET, "/tasks/\(taskId)/room/stream")
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        request.timeoutInterval = 3600
        return request
    }

    /// The output of one agent turn.
    func turnMessages(jobId: String) async throws -> [TaskMessage] {
        try await send(.GET, "/tasks/\(jobId)/messages", as: [TaskMessage].self)
    }

    /// Stops a running agent turn.
    func cancelTurn(jobId: String) async throws {
        try await sendNoContent(.POST, "/tasks/\(jobId)/cancel")
    }

    // MARK: - Files and pull requests of a task

    func attachments(taskId: String) async throws -> [Attachment] {
        try await send(.GET, "/tasks/\(taskId)/attachments", as: [Attachment].self)
    }

    func uploadAttachment(
        taskId: String, data: Data, name: String, contentType: String, sessionID: UUID? = nil
    ) async throws -> Attachment {
        try await uploadFile(
            path: "/tasks/\(taskId)/attachments", data: data, name: name, contentType: contentType, sessionID: sessionID
        )
    }

    /// Sends one file as multipart/form-data in the field "file".
    private func uploadFile(
        path: String, data: Data, name: String, contentType: String, sessionID: UUID? = nil
    ) async throws -> Attachment {
        try checkSession(sessionID)
        let boundary = "cotask-\(UUID().uuidString)"
        var request = try makeRequest(.POST, path)
        request.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        request.timeoutInterval = 300
        let safeName = name.replacingOccurrences(of: "\"", with: "_")
        var body = Data()
        body.append(Data("--\(boundary)\r\n".utf8))
        body.append(Data("Content-Disposition: form-data; name=\"file\"; filename=\"\(safeName)\"\r\n".utf8))
        body.append(Data("Content-Type: \(contentType)\r\n\r\n".utf8))
        body.append(data)
        body.append(Data("\r\n--\(boundary)--\r\n".utf8))
        request.httpBody = body
        return try decode(Attachment.self, from: try await perform(request, sessionID: sessionID))
    }

    func deleteAttachment(id: String) async throws {
        try await sendNoContent(.DELETE, "/attachments/\(id)")
    }

    /// The content of a file, for a thumbnail or a download.
    func attachmentContent(id: String) async throws -> Data {
        try await perform(makeRequest(.GET, "/attachments/\(id)/content"))
    }

    func linkPullRequest(taskId: String, url: String) async throws -> PullRequest {
        try await send(.POST, "/tasks/\(taskId)/pull-requests", body: ["url": url], as: PullRequest.self)
    }

    func unlinkPullRequest(id: String) async throws {
        try await sendNoContent(.DELETE, "/pull-requests/\(id)")
    }

    // MARK: - Agents

    func agents(includeArchived: Bool = false) async throws -> [Agent] {
        let query = includeArchived ? [URLQueryItem(name: "includeArchived", value: "true")] : nil
        return try await send(.GET, "/agents", query: query, as: [Agent].self)
    }

    func agent(id: String) async throws -> Agent {
        try await send(.GET, "/agents/\(id)", as: Agent.self)
    }

    func createAgent(_ input: AgentInput) async throws -> Agent {
        try await send(.POST, "/agents", body: input, as: Agent.self)
    }

    func updateAgent(id: String, _ input: AgentInput) async throws -> Agent {
        try await send(.PATCH, "/agents/\(id)", body: input, as: Agent.self)
    }

    /// Stops the agent from taking work and cancels its jobs.
    func archiveAgent(id: String) async throws -> Agent {
        try await send(.POST, "/agents/\(id)/archive", as: Agent.self)
    }

    func restoreAgent(id: String) async throws -> Agent {
        try await send(.POST, "/agents/\(id)/restore", as: Agent.self)
    }

    func agentJobs(id: String, limit: Int = 30) async throws -> [AgentJob] {
        try await send(.GET, "/agents/\(id)/jobs", query: [URLQueryItem(name: "limit", value: String(limit))], as: [AgentJob].self)
    }

    func cancelAgentJobs(id: String) async throws -> Agent {
        try await send(.POST, "/agents/\(id)/cancel-jobs", as: Agent.self)
    }

    func agentUsage(id: String, days: Int = 30) async throws -> AgentUsage {
        try await send(.GET, "/agents/\(id)/usage", query: [URLQueryItem(name: "days", value: String(days))], as: AgentUsage.self)
    }

    // MARK: - Machines

    func runtimes() async throws -> [Runtime] {
        try await send(.GET, "/runtimes", as: [Runtime].self)
    }

    /// The code for the connect command of one machine.
    func connectCode() async throws -> ConnectCode {
        try await send(.POST, "/daemon/connect-codes", as: ConnectCode.self)
    }

    /// Gives a machine a name that stays when its daemon registers again. An
    /// empty name goes back to the device name. Returns the runtimes of the user.
    func renameMachine(daemonId: String, name: String) async throws -> [Runtime] {
        try await send(.PATCH, "/machines/\(daemonId)", body: ["name": name], as: [Runtime].self)
    }

    /// Revokes the token of a machine; its daemon stops working.
    func disconnectMachine(daemonId: String) async throws {
        try await sendNoContent(.DELETE, "/machines/\(daemonId)")
    }

    // MARK: - Chat

    func chatSessions() async throws -> [ChatSession] {
        try await send(.GET, "/chat/sessions", as: [ChatSession].self)
    }

    func createChatSession(agentId: String, title: String) async throws -> ChatSession {
        try await send(.POST, "/chat/sessions", body: ["agentId": agentId, "title": title], as: ChatSession.self)
    }

    func renameChatSession(id: String, title: String) async throws -> ChatSession {
        try await send(.PATCH, "/chat/sessions/\(id)", body: ["title": title], as: ChatSession.self)
    }

    func deleteChatSession(id: String) async throws {
        try await sendNoContent(.DELETE, "/chat/sessions/\(id)")
    }

    func chatMessages(sessionId: String) async throws -> [ChatMessage] {
        try await send(.GET, "/chat/sessions/\(sessionId)/messages", as: [ChatMessage].self)
    }

    func sendChatMessage(sessionId: String, content: String) async throws -> SendChatMessageResponse {
        try await send(
            .POST, "/chat/sessions/\(sessionId)/messages",
            body: ["content": content], as: SendChatMessageResponse.self
        )
    }

    /// Sends a chat message once per client id (ADR 0017); a repeat returns the same turn.
    func sendChatMessage(sessionId: String, id: String, content: String, sessionID: UUID) async throws -> SendChatMessageResponse {
        let res = try await send(
            .POST, "/chat/sessions/\(sessionId)/messages/\(id)", body: ["content": content],
            sessionID: sessionID, as: SendChatMessageResponse.self
        )
        guard res.messageId == id else { throw APIError.unknown }
        return res
    }

    private struct ChatReceipt: Decodable {
        let accepted: Bool
        let messageId: String?
        let taskId: String?
        let createdAt: String?
    }

    /// The turn of the chat message with a client id, or nil when the session has none.
    func chatReceipt(sessionId: String, id: String, sessionID: UUID) async throws -> SendChatMessageResponse? {
        let r = try await send(.GET, "/chat/sessions/\(sessionId)/messages/\(id)", sessionID: sessionID, as: ChatReceipt.self)
        guard r.accepted else { return nil }
        guard let messageId = r.messageId, let taskId = r.taskId, let createdAt = r.createdAt else { throw APIError.unknown }
        return SendChatMessageResponse(messageId: messageId, taskId: taskId, createdAt: createdAt)
    }

    func pendingTask(sessionId: String) async throws -> PendingTask {
        try await send(.GET, "/chat/sessions/\(sessionId)/pending-task", as: PendingTask.self)
    }

    func markChatRead(sessionId: String) async throws {
        try await sendNoContent(.POST, "/chat/sessions/\(sessionId)/read")
    }

    /// The request of the live stream of a session (server-sent events).
    func chatStreamRequest(sessionId: String) throws -> URLRequest {
        var request = try makeRequest(.GET, "/chat/sessions/\(sessionId)/stream")
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        request.timeoutInterval = 3600
        return request
    }
}

// MARK: - Task query

/// Strongly typed wrapper over the GET /tasks filter query string.
struct TaskQuery: Equatable {
    var status: TaskStatus?
    var priority: Priority?
    var projectId: String?
    var noProject: Bool = false
    var assigneeAgentId: String?
    var search: String = ""
    var sortBy: SortBy = .updated
    var sortDir: SortDir = .desc

    /// The orders of the server: position, created, updated, priority, title.
    enum SortBy: String, CaseIterable, Identifiable {
        case updated
        case created
        case priority
        case title
        case position
        var id: String { rawValue }
        var title: String {
            switch self {
            case .updated: return "Updated"
            case .created: return "Created"
            case .priority: return "Priority"
            case .title: return "Title"
            case .position: return "Manual"
            }
        }
        /// The SF Symbol of the sort in its menu.
        var symbolName: String {
            switch self {
            case .updated: return "clock.arrow.circlepath"
            case .created: return "calendar.badge.plus"
            case .priority: return "chart.bar"
            case .title: return "textformat"
            case .position: return "hand.draw"
            }
        }
    }

    enum SortDir: String, CaseIterable, Identifiable {
        case asc, desc
        var id: String { rawValue }
        var title: String { self == .asc ? "Ascending" : "Descending" }
    }

    var queryItems: [URLQueryItem] {
        var items: [URLQueryItem] = []
        if let status { items.append(URLQueryItem(name: "status", value: status.rawValue)) }
        if let priority { items.append(URLQueryItem(name: "priority", value: String(priority.rawValue))) }
        if noProject {
            items.append(URLQueryItem(name: "noProject", value: "true"))
        } else if let projectId {
            items.append(URLQueryItem(name: "projectId", value: projectId))
        }
        if let assigneeAgentId, !assigneeAgentId.isEmpty {
            items.append(URLQueryItem(name: "assigneeAgentId", value: assigneeAgentId))
        }
        let trimmed = search.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { items.append(URLQueryItem(name: "search", value: trimmed)) }
        items.append(URLQueryItem(name: "sortBy", value: sortBy.rawValue))
        items.append(URLQueryItem(name: "sortDir", value: sortDir.rawValue))
        return items
    }
}

// MARK: - Type-erased Encodable

/// Wraps a heterogeneous Encodable so dictionaries of mixed values and
/// arbitrary request bodies can be JSON-encoded uniformly.
struct AnyEncodable: Encodable {
    private let encodeFunc: (Encoder) throws -> Void
    init(_ wrapped: Encodable) {
        self.encodeFunc = wrapped.encode
    }
    func encode(to encoder: Encoder) throws {
        try encodeFunc(encoder)
    }
}
