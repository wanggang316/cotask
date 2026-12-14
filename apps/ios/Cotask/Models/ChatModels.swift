import Foundation

// MARK: - Agents

/// An agent: an agent CLI on the machine of its owner.
struct Agent: Decodable, Hashable, Identifiable {
    let id: String
    /// The user who owns the agent; its jobs run on the machine of this user.
    let ownerId: String
    /// "private" or "team".
    let visibility: String
    /// The caller may bind the agent to the work of the team.
    let canBind: Bool
    let runtimeId: String
    let name: String
    let description: String
    let instructions: String
    let model: String
    let thinkingLevel: String
    let maxConcurrentTasks: Int
    let provider: String
    /// "online" or "offline": whether the machine of the agent is connected.
    let runtimeStatus: String
    let runtimeName: String
    let daemonId: String
    /// The kind and the OS of the machine of the agent; empty when not known.
    let machineKind: String
    let machineOs: String
    /// Set for an agent that no longer takes work.
    let archivedAt: String?
    let envKeys: [String]
    /// archived, offline, working or idle.
    let status: String
    let runningTasks: Int
    let queuedTasks: Int
    let createdAt: String
    let updatedAt: String

    enum CodingKeys: String, CodingKey {
        case id, ownerId, visibility, canBind, runtimeId, name, description, instructions, model, thinkingLevel
        case maxConcurrentTasks, provider, runtimeStatus, runtimeName, daemonId, machineKind, machineOs, archivedAt, envKeys
        case status, runningTasks, queuedTasks, createdAt, updatedAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String { ((try? c.decodeIfPresent(String.self, forKey: key)) ?? nil) ?? "" }
        id = try c.decode(String.self, forKey: .id)
        ownerId = text(.ownerId)
        let v = text(.visibility)
        visibility = v.isEmpty ? "private" : v
        canBind = ((try? c.decodeIfPresent(Bool.self, forKey: .canBind)) ?? nil) ?? false
        runtimeId = text(.runtimeId)
        name = text(.name)
        description = text(.description)
        instructions = text(.instructions)
        model = text(.model)
        thinkingLevel = text(.thinkingLevel)
        maxConcurrentTasks = ((try? c.decodeIfPresent(Int.self, forKey: .maxConcurrentTasks)) ?? nil) ?? 1
        provider = text(.provider)
        runtimeStatus = text(.runtimeStatus)
        runtimeName = text(.runtimeName)
        daemonId = text(.daemonId)
        machineKind = text(.machineKind)
        machineOs = text(.machineOs)
        archivedAt = (try? c.decodeIfPresent(String.self, forKey: .archivedAt)) ?? nil
        envKeys = ((try? c.decodeIfPresent([String].self, forKey: .envKeys)) ?? nil) ?? []
        let s = text(.status)
        status = s.isEmpty ? "idle" : s
        runningTasks = ((try? c.decodeIfPresent(Int.self, forKey: .runningTasks)) ?? nil) ?? 0
        queuedTasks = ((try? c.decodeIfPresent(Int.self, forKey: .queuedTasks)) ?? nil) ?? 0
        createdAt = text(.createdAt)
        updatedAt = text(.updatedAt)
    }

    var isOnline: Bool { runtimeStatus == "online" }
    var isArchived: Bool { archivedAt != nil }

    var label: String { name.isEmpty ? "Agent" : name }

    var spokenLabel: String {
        let brand = provider.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !brand.isEmpty, label.caseInsensitiveCompare(brand) != .orderedSame else { return label }
        return "\(label), \(brand)"
    }

    var displayStatus: String {
        if isArchived || status == "archived" { return isOnline ? "archived" : "offline · archived" }
        if !isOnline || status == "offline" { return "offline" }
        return "online · \(statusText)"
    }
}

// MARK: - Chat

/// A conversation of the user with one of the user's agents.
struct ChatSession: Decodable, Hashable, Identifiable {
    let id: String
    let agentId: String
    let title: String
    /// "active" or "archived".
    let status: String
    let hasUnread: Bool
    let createdAt: String
    let updatedAt: String

    enum CodingKeys: String, CodingKey { case id, agentId, title, status, hasUnread, createdAt, updatedAt }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        agentId = ((try? c.decodeIfPresent(String.self, forKey: .agentId)) ?? nil) ?? ""
        title = ((try? c.decodeIfPresent(String.self, forKey: .title)) ?? nil) ?? ""
        status = ((try? c.decodeIfPresent(String.self, forKey: .status)) ?? nil) ?? "active"
        hasUnread = ((try? c.decodeIfPresent(Bool.self, forKey: .hasUnread)) ?? nil) ?? false
        createdAt = ((try? c.decodeIfPresent(String.self, forKey: .createdAt)) ?? nil) ?? ""
        updatedAt = ((try? c.decodeIfPresent(String.self, forKey: .updatedAt)) ?? nil) ?? ""
    }
}

struct ChatMessage: Decodable, Hashable, Identifiable {
    let id: String
    let chatSessionId: String
    /// "user" or "assistant".
    let role: String
    let content: String
    /// The agent task that answered, for an assistant message.
    let taskId: String?
    let failureReason: String?
    let elapsedMs: Int?
    let createdAt: String

    enum CodingKeys: String, CodingKey {
        case id, chatSessionId, role, content, taskId, failureReason, elapsedMs, createdAt
    }

    init(id: String, chatSessionId: String, role: String, content: String, createdAt: String) {
        self.id = id
        self.chatSessionId = chatSessionId
        self.role = role
        self.content = content
        self.taskId = nil
        self.failureReason = nil
        self.elapsedMs = nil
        self.createdAt = createdAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        chatSessionId = ((try? c.decodeIfPresent(String.self, forKey: .chatSessionId)) ?? nil) ?? ""
        role = ((try? c.decodeIfPresent(String.self, forKey: .role)) ?? nil) ?? "assistant"
        content = ((try? c.decodeIfPresent(String.self, forKey: .content)) ?? nil) ?? ""
        taskId = (try? c.decodeIfPresent(String.self, forKey: .taskId)) ?? nil
        failureReason = (try? c.decodeIfPresent(String.self, forKey: .failureReason)) ?? nil
        elapsedMs = (try? c.decodeIfPresent(Int.self, forKey: .elapsedMs)) ?? nil
        createdAt = ((try? c.decodeIfPresent(String.self, forKey: .createdAt)) ?? nil) ?? ""
    }

    var isUser: Bool { role == "user" }
}

/// The agent task that answers the last message of a session, if one runs.
struct PendingTask: Decodable, Hashable {
    var taskId: String?
    /// queued, running, done or failed.
    var status: String?
    var createdAt: String?

    static let none = PendingTask(taskId: nil, status: nil, createdAt: nil)

    var isRunning: Bool { taskId != nil && status != "failed" && status != "done" }
}

struct SendChatMessageResponse: Decodable {
    let messageId: String
    let taskId: String
    let createdAt: String
}
