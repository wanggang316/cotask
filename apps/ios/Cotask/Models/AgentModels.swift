import Foundation

/// A machine of a user with one agent CLI: where agents run.
struct Runtime: Decodable, Hashable, Identifiable {
    let id: String
    let daemonId: String
    let name: String
    let provider: String
    let version: String
    /// "online" or "offline".
    let status: String
    /// The machine has a token from a connect command, which a person can revoke.
    let connected: Bool
    let lastSeenAt: String?

    enum CodingKeys: String, CodingKey { case id, daemonId, name, provider, version, status, connected, lastSeenAt }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String { ((try? c.decodeIfPresent(String.self, forKey: key)) ?? nil) ?? "" }
        id = try c.decode(String.self, forKey: .id)
        daemonId = text(.daemonId)
        name = text(.name)
        provider = text(.provider)
        version = text(.version)
        status = text(.status)
        connected = ((try? c.decodeIfPresent(Bool.self, forKey: .connected)) ?? nil) ?? false
        lastSeenAt = (try? c.decodeIfPresent(String.self, forKey: .lastSeenAt)) ?? nil
    }

    var isOnline: Bool { status == "online" }
}

/// The code of a connect command: it works one time, until `expiresAt`.
struct ConnectCode: Decodable {
    let code: String
    let expiresAt: String
}

/// One turn of an agent, for its activity list.
struct AgentJob: Decodable, Hashable, Identifiable {
    let id: String
    let kind: String
    let status: String
    let role: String
    let taskId: String?
    let taskIdentifier: String
    let taskTitle: String
    let chatSessionId: String?
    let failureReason: String
    let inputTokens: Int
    let outputTokens: Int
    let createdAt: String

    enum CodingKeys: String, CodingKey {
        case id, kind, status, role, taskId, taskIdentifier, taskTitle, chatSessionId, failureReason
        case inputTokens, outputTokens, createdAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String { ((try? c.decodeIfPresent(String.self, forKey: key)) ?? nil) ?? "" }
        func int(_ key: CodingKeys) -> Int { ((try? c.decodeIfPresent(Int.self, forKey: key)) ?? nil) ?? 0 }
        id = try c.decode(String.self, forKey: .id)
        kind = text(.kind)
        status = text(.status)
        role = text(.role)
        taskId = (try? c.decodeIfPresent(String.self, forKey: .taskId)) ?? nil
        taskIdentifier = text(.taskIdentifier)
        taskTitle = text(.taskTitle)
        chatSessionId = (try? c.decodeIfPresent(String.self, forKey: .chatSessionId)) ?? nil
        failureReason = text(.failureReason)
        inputTokens = int(.inputTokens)
        outputTokens = int(.outputTokens)
        createdAt = text(.createdAt)
    }
}

/// What an agent did in the last days.
struct AgentUsage: Decodable {
    let days: Int
    let turns: Int
    let completed: Int
    let failed: Int
    let inputTokens: Int
    let outputTokens: Int
    let cacheReadTokens: Int
    let cacheWriteTokens: Int
}

/// The fields of an agent that a person sets. Nil fields are not sent.
struct AgentInput: Encodable {
    var name: String?
    var description: String?
    var instructions: String?
    var runtimeId: String?
    var model: String?
    var maxConcurrentTasks: Int?
    /// "private" or "team".
    var visibility: String?
}

extension Agent {
    /// What the agent does now, in words.
    var statusText: String {
        switch status {
        case "archived": return "archived"
        case "offline": return "offline"
        case "working":
            return queuedTasks > 0 ? "working, \(queuedTasks) queued" : "working on \(runningTasks)"
        default:
            return queuedTasks > 0 ? "\(queuedTasks) queued" : "idle"
        }
    }
}

/// The address of the server for a connect command: the API address without `/api`.
var serverAddress: String {
    var url = apiBaseURL
    while url.hasSuffix("/") { url.removeLast() }
    if url.hasSuffix("/api") { url.removeLast(4) }
    return url
}

/// A large number, short: 1.2k, 3.4M.
func compactNumber(_ n: Int) -> String {
    switch n {
    case 1_000_000...: return String(format: "%.1fM", Double(n) / 1_000_000)
    case 1_000...: return String(format: "%.1fk", Double(n) / 1_000)
    default: return String(n)
    }
}
