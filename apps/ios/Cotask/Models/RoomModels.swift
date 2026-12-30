import Foundation

// MARK: - Free-form JSON

/// A JSON value of a payload whose shape depends on its type, such as the
/// payload of a room event.
enum JSONValue: Decodable, Hashable {
    case string(String)
    case number(Double)
    case bool(Bool)
    case array([JSONValue])
    case object([String: JSONValue])
    case null

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() {
            self = .null
        } else if let v = try? c.decode(Bool.self) {
            self = .bool(v)
        } else if let v = try? c.decode(Double.self) {
            self = .number(v)
        } else if let v = try? c.decode(String.self) {
            self = .string(v)
        } else if let v = try? c.decode([JSONValue].self) {
            self = .array(v)
        } else if let v = try? c.decode([String: JSONValue].self) {
            self = .object(v)
        } else {
            self = .null
        }
    }

    var string: String {
        if case .string(let s) = self { return s }
        return ""
    }

    var int: Int {
        if case .number(let n) = self { return Int(n) }
        return 0
    }

    var bool: Bool {
        if case .bool(let b) = self { return b }
        return false
    }

    var strings: [String] {
        if case .array(let list) = self {
            return list.compactMap { if case .string(let s) = $0 { return s } else { return nil } }
        }
        return []
    }

    /// A compact text form, for the input of a tool call.
    var text: String {
        switch self {
        case .string(let s): return s
        case .number(let n): return n == n.rounded() ? String(Int(n)) : String(n)
        case .bool(let b): return b ? "true" : "false"
        case .null: return ""
        case .array(let list): return "[" + list.map(\.text).joined(separator: ", ") + "]"
        case .object(let dict):
            return dict.keys.sorted().map { "\($0): \(dict[$0]?.text ?? "")" }.joined(separator: "\n")
        }
    }
}

extension Dictionary where Key == String, Value == JSONValue {
    func str(_ key: String) -> String { self[key]?.string ?? "" }
    func int(_ key: String) -> Int { self[key]?.int ?? 0 }
    func bool(_ key: String) -> Bool { self[key]?.bool ?? false }
    func strings(_ key: String) -> [String] { self[key]?.strings ?? [] }
}

/// Decodes an array that the server can send as null.
private extension KeyedDecodingContainer {
    func list<T: Decodable>(_ type: T.Type, _ key: Key) -> [T] {
        ((try? decodeIfPresent([T].self, forKey: key)) ?? nil) ?? []
    }

    func text(_ key: Key) -> String {
        ((try? decodeIfPresent(String.self, forKey: key)) ?? nil) ?? ""
    }
}

// MARK: - Room

/// The room of a task: who works on it, the run that works now, and what
/// waits for a person.
struct Room: Decodable, Hashable {
    let taskId: String
    let status: RoomStatus
    let detail: String
    /// Why no new run starts: "", cancelled, failed or finished.
    let parked: String
    let run: RoomRun?
    let roles: [RoomRole]
    /// The owner of the task; nil when the project has no owner.
    let owner: RoomOwner?
    let pendingWorkerQuestions: [RoomWorkerQuestion]
    let workspace: RoomWorkspace?
    let hygieneWarnings: [String]
    let lastSeq: Int

    enum CodingKeys: String, CodingKey {
        case taskId, status, detail, parked, run, roles, owner, pendingWorkerQuestions, workspace, hygieneWarnings, lastSeq
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        taskId = try c.decode(String.self, forKey: .taskId)
        status = (try? c.decode(RoomStatus.self, forKey: .status)) ?? .idle
        detail = c.text(.detail)
        parked = c.text(.parked)
        run = try? c.decodeIfPresent(RoomRun.self, forKey: .run)
        roles = c.list(RoomRole.self, .roles)
        owner = try? c.decodeIfPresent(RoomOwner.self, forKey: .owner)
        pendingWorkerQuestions = c.list(RoomWorkerQuestion.self, .pendingWorkerQuestions)
        workspace = try? c.decodeIfPresent(RoomWorkspace.self, forKey: .workspace)
        hygieneWarnings = c.list(String.self, .hygieneWarnings)
        lastSeq = (try? c.decode(Int.self, forKey: .lastSeq)) ?? 0
    }

    /// Whether any agent works in the room: a workflow or an owner.
    var hasWorkflow: Bool { !roles.isEmpty || owner != nil }
}

struct RoomRun: Decodable, Hashable {
    let id: String
    let workflow: String
    let status: String
    let stepId: String
    /// What the run waits for: "turn" (an agent works) or "input" (a reply).
    let waitKind: String
    let role: String
    let jobId: String
    let attention: RoomAttention?
    let startedAt: String
    /// Why the job the run waits for has not started; empty when it runs.
    let waiting: String

    enum CodingKeys: String, CodingKey {
        case id, workflow, status, stepId, waitKind, role, jobId, attention, startedAt, waiting
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.text(.id)
        workflow = c.text(.workflow)
        status = c.text(.status)
        stepId = c.text(.stepId)
        waitKind = c.text(.waitKind)
        role = c.text(.role)
        jobId = c.text(.jobId)
        attention = try? c.decodeIfPresent(RoomAttention.self, forKey: .attention)
        startedAt = c.text(.startedAt)
        waiting = c.text(.waiting)
    }
}

/// A run that needs a decision of a person.
struct RoomAttention: Decodable, Hashable {
    let kind: String
    let reason: String
    let stepId: String
    let actions: [String]
    let verdicts: [String]

    enum CodingKeys: String, CodingKey { case kind, reason, stepId, actions, verdicts }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = c.text(.kind)
        reason = c.text(.reason)
        stepId = c.text(.stepId)
        actions = c.list(String.self, .actions)
        verdicts = c.list(String.self, .verdicts)
    }
}

struct RoomRole: Decodable, Hashable, Identifiable {
    let role: String
    let agentId: String
    let agentName: String
    /// The provider of the agent (claude, codex…), for its brand mark.
    let agentProvider: String
    /// What the role does, for a role of the state table.
    let label: String

    var id: String { role }
    var name: String { label.isEmpty ? role : label }

    enum CodingKeys: String, CodingKey { case role, agentId, agentName, agentProvider, label }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        role = c.text(.role)
        agentId = c.text(.agentId)
        agentName = c.text(.agentName)
        agentProvider = c.text(.agentProvider)
        label = c.text(.label)
    }
}

struct RoomOwner: Decodable, Hashable {
    let agentId: String
    let agentName: String
    let working: Bool
    let jobId: String
    /// Set while the owner waits for the person.
    let ask: RoomAsk?

    enum CodingKeys: String, CodingKey { case agentId, agentName, working, jobId, ask }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        agentId = c.text(.agentId)
        agentName = c.text(.agentName)
        working = (try? c.decode(Bool.self, forKey: .working)) ?? false
        jobId = c.text(.jobId)
        ask = try? c.decodeIfPresent(RoomAsk.self, forKey: .ask)
    }
}

struct RoomAsk: Decodable, Hashable {
    /// "waiting" (a question) or "escalate" (a decision).
    let status: String
    let text: String
    let options: [String]
    let recommended: Int
    let questions: [StructuredQuestion]

    enum CodingKeys: String, CodingKey {
        case status, text, options, recommended, questions
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        status = c.text(.status)
        text = c.text(.text)
        options = c.list(String.self, .options)
        recommended = (try? c.decodeIfPresent(Int.self, forKey: .recommended)) ?? 0
        questions = c.list(StructuredQuestion.self, .questions)
    }
}

struct RoomWorkerQuestion: Decodable, Hashable, Identifiable {
    let id: String
    let role: String
    let stepId: String
    let question: String
    let askedAt: String

    enum CodingKeys: String, CodingKey {
        case id, role, stepId, question, askedAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = c.text(.id)
        role = c.text(.role)
        stepId = c.text(.stepId)
        question = c.text(.question)
        askedAt = c.text(.askedAt)
    }
}

struct RoomWorkspace: Decodable, Hashable {
    let path: String
    let branch: String
    let base: String
}

/// The key of the owner in the roles of a room.
let ownerRole = "owner"

/// One entry of the timeline of a room.
struct RoomEvent: Decodable, Hashable, Identifiable {
    let taskId: String
    let seq: Int
    let type: String
    let runId: String?
    let payload: [String: JSONValue]
    let createdAt: String
    /// The person who made the event; nil for an agent, the workflow or an integration.
    let author: RoomAuthor?

    var id: Int { seq }

    enum CodingKeys: String, CodingKey { case taskId, seq, type, runId, payload, createdAt, author }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        taskId = try c.decode(String.self, forKey: .taskId)
        seq = try c.decode(Int.self, forKey: .seq)
        type = try c.decode(String.self, forKey: .type)
        runId = try? c.decodeIfPresent(String.self, forKey: .runId)
        payload = ((try? c.decodeIfPresent([String: JSONValue].self, forKey: .payload)) ?? nil) ?? [:]
        createdAt = c.text(.createdAt)
        author = try? c.decodeIfPresent(RoomAuthor.self, forKey: .author)
    }
}

struct RoomAuthor: Decodable, Hashable {
    let id: String
    let name: String
}

/// What a person can do about a run that needs attention.
enum RoomResolveAction: String, CaseIterable {
    case retry, accept, skip, cancel, restart

    var title: String {
        switch self {
        case .retry: return "Try again"
        case .accept: return "Accept"
        case .skip: return "Skip step"
        case .cancel: return "Cancel run"
        case .restart: return "Run again"
        }
    }
}

// MARK: - Project states

/// A state of a project, with its line in the state table.
struct ProjectState: Decodable, Hashable, Identifiable {
    let id: String
    let projectId: String
    let name: String
    let category: TaskStatus
    let position: Double
    /// Who works on a task in this state: "" (a person decides), "agent" or "owner".
    let handler: String
    let agentId: String?
    let skillId: String?
    let nextStateId: String?
    let backStateId: String?

    enum CodingKeys: String, CodingKey {
        case id, projectId, name, category, position, handler, agentId, skillId, nextStateId, backStateId
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        projectId = c.text(.projectId)
        name = try c.decode(String.self, forKey: .name)
        category = (try? c.decode(TaskStatus.self, forKey: .category)) ?? .backlog
        position = (try? c.decode(Double.self, forKey: .position)) ?? 0
        handler = c.text(.handler)
        agentId = (try? c.decodeIfPresent(String.self, forKey: .agentId)) ?? nil
        skillId = (try? c.decodeIfPresent(String.self, forKey: .skillId)) ?? nil
        nextStateId = (try? c.decodeIfPresent(String.self, forKey: .nextStateId)) ?? nil
        backStateId = (try? c.decodeIfPresent(String.self, forKey: .backStateId)) ?? nil
    }
}

extension Array where Element == ProjectState {
    /// Whether the project uses the state table: one of its states has a handler.
    var hasHandlers: Bool { contains { !$0.handler.isEmpty } }

    func state(_ id: String?) -> ProjectState? {
        guard let id else { return nil }
        return first { $0.id == id }
    }
}

// MARK: - Pull requests and files

enum PullRequestState: String, Decodable, Hashable {
    case open, closed, merged
}

struct PullRequest: Decodable, Hashable, Identifiable {
    let id: String
    let taskId: String
    let repo: String
    let number: Int
    let url: String
    let title: String
    let state: PullRequestState
    let draft: Bool

    enum CodingKeys: String, CodingKey { case id, taskId, repo, number, url, title, state, draft }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        taskId = c.text(.taskId)
        repo = c.text(.repo)
        number = (try? c.decode(Int.self, forKey: .number)) ?? 0
        url = c.text(.url)
        title = c.text(.title)
        state = (try? c.decode(PullRequestState.self, forKey: .state)) ?? .open
        draft = (try? c.decode(Bool.self, forKey: .draft)) ?? false
    }
}

/// A file of a task.
struct Attachment: Decodable, Hashable, Identifiable {
    let id: String
    let taskId: String
    let name: String
    let contentType: String
    let size: Int
    /// Who added the file: user, owner or agent.
    let createdBy: String
    let createdAt: String

    enum CodingKeys: String, CodingKey { case id, taskId, name, contentType, size, createdBy, createdAt }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        taskId = c.text(.taskId)
        name = c.text(.name)
        contentType = c.text(.contentType)
        size = (try? c.decode(Int.self, forKey: .size)) ?? 0
        let by = c.text(.createdBy)
        createdBy = by.isEmpty ? "user" : by
        createdAt = c.text(.createdAt)
    }

    /// A file named by a message of the channel of a project.
    init(id: String, name: String, contentType: String, size: Int) {
        self.id = id
        self.taskId = ""
        self.name = name
        self.contentType = contentType
        self.size = size
        self.createdBy = "user"
        self.createdAt = ""
    }

    var isImage: Bool { contentType.hasPrefix("image/") }
}

// MARK: - The work of a turn

/// One item of the output of an agent turn: text, thinking, a tool call or its result.
struct TaskMessage: Decodable, Hashable, Identifiable {
    let taskId: String
    let seq: Int
    /// text, thinking, tool_use, tool_result or error.
    let type: String
    let tool: String
    let content: String
    let input: JSONValue?
    let output: String

    var id: Int { seq }

    enum CodingKeys: String, CodingKey { case taskId, seq, type, tool, content, input, output }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        taskId = c.text(.taskId)
        seq = (try? c.decode(Int.self, forKey: .seq)) ?? 0
        type = c.text(.type)
        tool = c.text(.tool)
        content = c.text(.content)
        input = try? c.decodeIfPresent(JSONValue.self, forKey: .input)
        output = c.text(.output)
    }
}

/// A human friendly file size.
enum ByteFormatting {
    static func string(_ bytes: Int) -> String {
        ByteCountFormatter.string(fromByteCount: Int64(bytes), countStyle: .file)
    }
}

/// The time of a room event, short: the time today, the date before.
enum TimeFormatting {
    private static let time: DateFormatter = {
        let f = DateFormatter()
        f.dateStyle = .none
        f.timeStyle = .short
        return f
    }()

    private static let dateTime: DateFormatter = {
        let f = DateFormatter()
        f.dateStyle = .short
        f.timeStyle = .short
        return f
    }()

    private static let long: DateFormatter = {
        let f = DateFormatter()
        f.dateStyle = .long
        f.timeStyle = .short
        return f
    }()

    /// The date and the time in full, e.g. "November 16, 2026 at 0:19".
    static func full(_ string: String) -> String {
        guard let d = DateFormatting.date(from: string) else { return "" }
        return long.string(from: d)
    }

    static func short(_ string: String) -> String {
        guard let d = DateFormatting.date(from: string) else { return "" }
        return Calendar.current.isDateInToday(d) ? time.string(from: d) : dateTime.string(from: d)
    }

    /// The time since, in one short unit: "now", "5m", "3h", "2d", "8w", "1y".
    static func compact(_ string: String, now: Date = Date()) -> String {
        guard let d = DateFormatting.date(from: string) else { return "" }
        let s = max(0, now.timeIntervalSince(d))
        switch s {
        case ..<60: return "now"
        case ..<3600: return "\(Int(s / 60))m"
        case ..<86_400: return "\(Int(s / 3600))h"
        case ..<(7 * 86_400): return "\(Int(s / 86_400))d"
        case ..<(365 * 86_400): return "\(Int(s / (7 * 86_400)))w"
        default: return "\(Int(s / (365 * 86_400)))y"
        }
    }
}
