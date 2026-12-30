import Foundation

// MARK: - The bot and the channel of a project (ADR 0015)

/// One entry of the channel of a project: a message of a person or of the
/// bot, something the bot did, a notice that woke it, a turn of the bot, or
/// a change of the settings that the bot proposes.
struct ChannelEvent: Decodable, Hashable, Identifiable {
    let parts: [ChannelPart]
    let seq: Int
    let type: String
    let payload: [String: JSONValue]
    /// The name of the person of the event; empty for the bot and the server.
    let author: String
    let createdAt: String

    struct ReplyTarget: Decodable, Hashable {
        let part: Int
        let sourceText: String
        let identifier: String?

        var label: String {
            let key = identifier.flatMap { $0.isEmpty ? nil : $0 } ?? "Part \(part)"
            return "\(key) · \(sourceText)"
        }
    }

    private enum ReplyKeys: String, CodingKey { case parts }
    let replyTargets: [ReplyTarget]

    // Keep the pending destination even if another part binds before upload.
    // Nested replies and owner questions inherit their server-side part.
    var pendingReplyPart: Int? {
        replyTargets.isEmpty && payload.str("by") == "user" && payload["replyTo"] == nil ? 1 : nil
    }

    var id: Int { seq }

    /// The files that a person added to a message.
    var files: [Attachment] {
        guard case .array(let list)? = payload["files"] else { return [] }
        return list.compactMap { item in
            guard case .object(let f) = item, !f.str("id").isEmpty else { return nil }
            let name = f.str("name")
            return Attachment(
                id: f.str("id"),
                name: name.isEmpty ? "file" : name,
                contentType: f.str("contentType"),
                size: f.int("size")
            )
        }
    }

    enum CodingKeys: String, CodingKey { case seq, type, payload, author, createdAt, parts }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        parts = try c.decodeIfPresent([ChannelPart].self, forKey: .parts) ?? []
        seq = try c.decode(Int.self, forKey: .seq)
        let targets = try decoder.container(keyedBy: ReplyKeys.self)
        replyTargets = try targets.decodeIfPresent([ReplyTarget].self, forKey: .parts) ?? []
        type = try c.decode(String.self, forKey: .type)
        payload = ((try? c.decodeIfPresent([String: JSONValue].self, forKey: .payload)) ?? nil) ?? [:]
        author = ((try? c.decodeIfPresent(String.self, forKey: .author)) ?? nil) ?? ""
        createdAt = ((try? c.decodeIfPresent(String.self, forKey: .createdAt)) ?? nil) ?? ""
    }
}

struct ChannelPart: Decodable, Hashable, Identifiable {
    struct Candidate: Decodable, Hashable, Identifiable {
        let id: String
        let identifier: String
        let title: String
    }

    let part: Int
    let sourceText: String
    let identifier: String
    let handling: String
    let candidates: [Candidate]
    var id: Int { part }

    var status: String {
        switch handling {
        case "pending": "Needs a destination"
        case "failed": "Owner unavailable"
        case "handed_off": "Draft with owner"
        case "forwarded": "Sent to issue"
        case "backlog": "Backlog"
        case "started": "Started"
        case "canceled": "Canceled"
        default: handling
        }
    }
}

/// What the bot of a project needs from a person.
struct ProjectBotAsk: Decodable, Hashable {
    /// waiting | escalate
    let status: String
    let text: String
    let options: [String]
    let recommended: Int
    let questions: [StructuredQuestion]

    enum CodingKeys: String, CodingKey { case status, text, options, recommended, questions }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        status = ((try? c.decodeIfPresent(String.self, forKey: .status)) ?? nil) ?? ""
        text = ((try? c.decodeIfPresent(String.self, forKey: .text)) ?? nil) ?? ""
        options = ((try? c.decodeIfPresent([String].self, forKey: .options)) ?? nil) ?? []
        recommended = ((try? c.decodeIfPresent(Int.self, forKey: .recommended)) ?? nil) ?? 0
        questions = ((try? c.decodeIfPresent([StructuredQuestion].self, forKey: .questions)) ?? nil) ?? []
    }
}

enum OwnerWork: String, Hashable {
    case queued, active, waiting, failed

    var label: String {
        switch self {
        case .queued: "Owner queued"
        case .active: "Owner active"
        case .waiting: "Waiting for input"
        case .failed: "Owner failed"
        }
    }

    var symbol: String {
        switch self {
        case .queued: "clock"
        case .active: "bolt.fill"
        case .waiting: "bubble.left"
        case .failed: "exclamationmark.triangle"
        }
    }
}

/// Who the bot of a project is, and whether it works, pauses or asks.
struct ProjectBot: Decodable, Hashable {
    let agentId: String?
    let agentName: String
    /// The provider of the agent of the bot, for its brand mark.
    let agentProvider: String
    let status: BotStatus?
    let working: Bool
    /// The running turn; empty when no turn runs.
    let jobId: String
    /// Why the bot pauses; empty when it does not.
    let paused: String
    let limited: Bool
    let ask: ProjectBotAsk?
    let ownerWork: [String: OwnerWork]

    enum CodingKeys: String, CodingKey { case agentId, agentName, agentProvider, status, working, jobId, paused, limited, ask, ownerWork }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        agentId = (try? c.decodeIfPresent(String.self, forKey: .agentId)) ?? nil
        agentName = ((try? c.decodeIfPresent(String.self, forKey: .agentName)) ?? nil) ?? ""
        agentProvider = ((try? c.decodeIfPresent(String.self, forKey: .agentProvider)) ?? nil) ?? ""
        status = try? c.decode(BotStatus.self, forKey: .status)
        working = ((try? c.decodeIfPresent(Bool.self, forKey: .working)) ?? nil) ?? false
        jobId = ((try? c.decodeIfPresent(String.self, forKey: .jobId)) ?? nil) ?? ""
        paused = ((try? c.decodeIfPresent(String.self, forKey: .paused)) ?? nil) ?? ""
        limited = ((try? c.decodeIfPresent(Bool.self, forKey: .limited)) ?? nil) ?? false
        let work = try? c.decode([String: String].self, forKey: .ownerWork)
        ownerWork = work?.compactMapValues(OwnerWork.init(rawValue:)) ?? [:]
        ask = (try? c.decodeIfPresent(ProjectBotAsk.self, forKey: .ask)) ?? nil
    }

    /// The name to show for the bot.
    var name: String { agentName.isEmpty ? "Bot" : agentName }
}

/// One entry of the output of the running turn of a bot: `text` is Markdown
/// that the agent wrote, `step` a short line on what it does.
struct BotOutputLine: Decodable, Hashable, Identifiable {
    let seq: Int
    let kind: String
    let text: String

    var id: Int { seq }
    var isStep: Bool { kind == "step" }
}

/// The output of the running turn of a bot so far, for the loading bubble of
/// the channel. The history of the channel does not keep it.
struct BotOutput: Decodable, Hashable {
    /// The running turn; empty when no turn runs.
    var jobId: String
    /// The topic chat of the running turn; nil for Home Channel.
    var chatId: String?
    var lines: [BotOutputLine]

    enum CodingKeys: String, CodingKey { case jobId, chatId, lines }

    init(jobId: String, chatId: String? = nil, lines: [BotOutputLine]) {
        self.jobId = jobId
        self.chatId = (chatId?.isEmpty == false) ? chatId : nil
        self.lines = lines
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        jobId = ((try? c.decodeIfPresent(String.self, forKey: .jobId)) ?? nil) ?? ""
        let rawChatId = (try? c.decodeIfPresent(String.self, forKey: .chatId)) ?? nil
        chatId = (rawChatId?.isEmpty == false) ? rawChatId : nil
        lines = ((try? c.decodeIfPresent([BotOutputLine].self, forKey: .lines)) ?? nil) ?? []
    }

    /// Adds the new lines of a turn. Lines of another turn replace the
    /// output; a line with a known seq replaces the earlier one. Frames for a
    /// different chat scope are ignored.
    func merging(_ next: BotOutput) -> BotOutput {
        guard (next.chatId ?? "") == (chatId ?? "") else { return self }
        guard next.jobId == jobId else {
            return BotOutput(jobId: next.jobId, chatId: next.chatId, lines: next.lines.sorted { $0.seq < $1.seq })
        }
        var bySeq = Dictionary(lines.map { ($0.seq, $0) }, uniquingKeysWith: { _, new in new })
        for line in next.lines { bySeq[line.seq] = line }
        return BotOutput(jobId: jobId, chatId: chatId ?? next.chatId, lines: bySeq.values.sorted { $0.seq < $1.seq })
    }
}

// MARK: - Bot Charter & Durable Memory

struct BotCharter: Decodable, Hashable {
    let projectId: String
    let purpose: String
    let howIWork: String
    let neverRules: String
    let trustedGithubLogins: [String]
    let version: Int
    let onboardingState: String

    enum CodingKeys: String, CodingKey {
        case projectId, purpose, howIWork, neverRules, trustedGithubLogins, version, onboardingState
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        projectId = ((try? c.decodeIfPresent(String.self, forKey: .projectId)) ?? nil) ?? ""
        purpose = ((try? c.decodeIfPresent(String.self, forKey: .purpose)) ?? nil) ?? ""
        howIWork = ((try? c.decodeIfPresent(String.self, forKey: .howIWork)) ?? nil) ?? ""
        neverRules = ((try? c.decodeIfPresent(String.self, forKey: .neverRules)) ?? nil) ?? ""
        trustedGithubLogins = ((try? c.decodeIfPresent([String].self, forKey: .trustedGithubLogins)) ?? nil) ?? []
        version = ((try? c.decodeIfPresent(Int.self, forKey: .version)) ?? nil) ?? 1
        onboardingState = ((try? c.decodeIfPresent(String.self, forKey: .onboardingState)) ?? nil) ?? "done"
    }
}

struct BotMemoryFact: Decodable, Hashable, Identifiable {
    let id: String
    let projectId: String
    let content: String
    let sourceRef: String
    let createdByRole: String
    let createdAt: String

    enum CodingKeys: String, CodingKey {
        case id, projectId, content, sourceRef, createdByRole, createdAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        projectId = ((try? c.decodeIfPresent(String.self, forKey: .projectId)) ?? nil) ?? ""
        content = ((try? c.decodeIfPresent(String.self, forKey: .content)) ?? nil) ?? ""
        sourceRef = ((try? c.decodeIfPresent(String.self, forKey: .sourceRef)) ?? nil) ?? ""
        createdByRole = ((try? c.decodeIfPresent(String.self, forKey: .createdByRole)) ?? nil) ?? "user"
        createdAt = ((try? c.decodeIfPresent(String.self, forKey: .createdAt)) ?? nil) ?? ""
    }
}

struct BotMemoryTopicSummary: Decodable, Hashable, Identifiable {
    let slug: String
    let title: String
    let updatedAt: String
    var id: String { slug }
}

struct BotMemoryTopic: Decodable, Hashable, Identifiable {
    let id: String
    let slug: String
    let title: String
    let content: String
    let updatedAt: String
}

struct BotMemorySnapshot: Decodable, Hashable {
    let version: Int
    let facts: [BotMemoryFact]
    let topics: [BotMemoryTopicSummary]

    enum CodingKeys: String, CodingKey { case version, facts, topics }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = ((try? c.decodeIfPresent(Int.self, forKey: .version)) ?? nil) ?? 0
        facts = ((try? c.decodeIfPresent([BotMemoryFact].self, forKey: .facts)) ?? nil) ?? []
        topics = ((try? c.decodeIfPresent([BotMemoryTopicSummary].self, forKey: .topics)) ?? nil) ?? []
    }
}

// MARK: - Bot Settings, Work Dispatches & Topic Chats

struct BotSettings: Decodable, Hashable {
    let projectId: String
    let codeWorkMode: String
    let askMode: String
    let defaultModel: String
    let defaultThinkingLevel: String

    enum CodingKeys: String, CodingKey {
        case projectId, codeWorkMode, askMode, defaultModel, defaultThinkingLevel
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        projectId = ((try? c.decodeIfPresent(String.self, forKey: .projectId)) ?? nil) ?? ""
        codeWorkMode = ((try? c.decodeIfPresent(String.self, forKey: .codeWorkMode)) ?? nil) ?? "delegate"
        askMode = ((try? c.decodeIfPresent(String.self, forKey: .askMode)) ?? nil) ?? "structured"
        defaultModel = ((try? c.decodeIfPresent(String.self, forKey: .defaultModel)) ?? nil) ?? ""
        defaultThinkingLevel = ((try? c.decodeIfPresent(String.self, forKey: .defaultThinkingLevel)) ?? nil) ?? ""
    }
}

struct BotWorkItem: Decodable, Hashable, Identifiable {
    let taskId: String
    let identifier: String
    let title: String
    let status: String
    let state: String
    let roomStatus: String
    let role: String
    let jobStatus: String
    let agentName: String
    let prUrl: String
    let prState: String

    var id: String { taskId }

    enum CodingKeys: String, CodingKey {
        case taskId, identifier, title, status, state, roomStatus, role, jobStatus, agentName, prUrl, prState
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        taskId = try c.decode(String.self, forKey: .taskId)
        identifier = ((try? c.decodeIfPresent(String.self, forKey: .identifier)) ?? nil) ?? ""
        title = ((try? c.decodeIfPresent(String.self, forKey: .title)) ?? nil) ?? ""
        status = ((try? c.decodeIfPresent(String.self, forKey: .status)) ?? nil) ?? ""
        state = ((try? c.decodeIfPresent(String.self, forKey: .state)) ?? nil) ?? ""
        roomStatus = ((try? c.decodeIfPresent(String.self, forKey: .roomStatus)) ?? nil) ?? "idle"
        role = ((try? c.decodeIfPresent(String.self, forKey: .role)) ?? nil) ?? ""
        jobStatus = ((try? c.decodeIfPresent(String.self, forKey: .jobStatus)) ?? nil) ?? ""
        agentName = ((try? c.decodeIfPresent(String.self, forKey: .agentName)) ?? nil) ?? ""
        prUrl = ((try? c.decodeIfPresent(String.self, forKey: .prUrl)) ?? nil) ?? ""
        prState = ((try? c.decodeIfPresent(String.self, forKey: .prState)) ?? nil) ?? ""
    }
}

struct BotChat: Decodable, Hashable, Identifiable {
    let id: String
    let projectId: String
    let title: String
    let status: String
    let resultsTo: String
    let lastAsk: String
    let lastSaid: String
    let updatedAt: String

    enum CodingKeys: String, CodingKey {
        case id, projectId, title, status, resultsTo, lastAsk, lastSaid, updatedAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        projectId = ((try? c.decodeIfPresent(String.self, forKey: .projectId)) ?? nil) ?? ""
        title = ((try? c.decodeIfPresent(String.self, forKey: .title)) ?? nil) ?? ""
        status = ((try? c.decodeIfPresent(String.self, forKey: .status)) ?? nil) ?? "open"
        resultsTo = ((try? c.decodeIfPresent(String.self, forKey: .resultsTo)) ?? nil) ?? "none"
        lastAsk = ((try? c.decodeIfPresent(String.self, forKey: .lastAsk)) ?? nil) ?? ""
        lastSaid = ((try? c.decodeIfPresent(String.self, forKey: .lastSaid)) ?? nil) ?? ""
        updatedAt = ((try? c.decodeIfPresent(String.self, forKey: .updatedAt)) ?? nil) ?? ""
    }
}

struct MutedThread: Decodable, Hashable, Identifiable {
    let id: String
    let source: String
    let externalChatId: String
    let threadId: String
    let reason: String
    let createdAt: String
}

// MARK: - Proactive Look-Around, Suggestions & Cross-Bot Mail

struct LookAroundSettings: Decodable, Hashable {
    let projectId: String
    let enabled: Bool
    let intervalMin: Int
    let focus: String
    let lastAt: String?
    let nextAt: String?

    enum CodingKeys: String, CodingKey {
        case projectId, enabled, intervalMin, focus, lastAt, nextAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        projectId = ((try? c.decodeIfPresent(String.self, forKey: .projectId)) ?? nil) ?? ""
        enabled = ((try? c.decodeIfPresent(Bool.self, forKey: .enabled)) ?? nil) ?? false
        intervalMin = ((try? c.decodeIfPresent(Int.self, forKey: .intervalMin)) ?? nil) ?? 1440
        focus = ((try? c.decodeIfPresent(String.self, forKey: .focus)) ?? nil) ?? ""
        lastAt = (try? c.decodeIfPresent(String.self, forKey: .lastAt)) ?? nil
        nextAt = (try? c.decodeIfPresent(String.self, forKey: .nextAt)) ?? nil
    }
}

struct ProposedTask: Decodable, Hashable {
    let title: String
    let description: String
    let priority: Int
    let doneMeans: String

    enum CodingKeys: String, CodingKey { case title, description, priority, doneMeans }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        title = ((try? c.decodeIfPresent(String.self, forKey: .title)) ?? nil) ?? ""
        description = ((try? c.decodeIfPresent(String.self, forKey: .description)) ?? nil) ?? ""
        priority = ((try? c.decodeIfPresent(Int.self, forKey: .priority)) ?? nil) ?? 0
        doneMeans = ((try? c.decodeIfPresent(String.self, forKey: .doneMeans)) ?? nil) ?? ""
    }
}

struct BotSuggestion: Decodable, Hashable, Identifiable {
    let id: String
    let projectId: String
    let dedupeKey: String
    let title: String
    let rationale: String
    let status: String
    let taskId: String?
    let createdAt: String

    enum CodingKeys: String, CodingKey {
        case id, projectId, dedupeKey, title, rationale, status, taskId, createdAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        projectId = ((try? c.decodeIfPresent(String.self, forKey: .projectId)) ?? nil) ?? ""
        dedupeKey = ((try? c.decodeIfPresent(String.self, forKey: .dedupeKey)) ?? nil) ?? ""
        title = ((try? c.decodeIfPresent(String.self, forKey: .title)) ?? nil) ?? ""
        rationale = ((try? c.decodeIfPresent(String.self, forKey: .rationale)) ?? nil) ?? ""
        status = ((try? c.decodeIfPresent(String.self, forKey: .status)) ?? nil) ?? "open"
        taskId = (try? c.decodeIfPresent(String.self, forKey: .taskId)) ?? nil
        createdAt = ((try? c.decodeIfPresent(String.self, forKey: .createdAt)) ?? nil) ?? ""
    }
}

struct TeamBot: Decodable, Hashable, Identifiable {
    let projectId: String
    let projectKey: String
    let projectName: String
    let agentId: String
    let agentName: String
    let purpose: String
    let status: String

    var id: String { projectId }
}

struct MailReply: Decodable, Hashable {
    let body: String
    let byRole: String
    let createdAt: String
}

struct AgentMail: Decodable, Hashable, Identifiable {
    let id: String
    let teamId: String
    let kind: String
    let fromRole: String
    let subject: String
    let body: String
    let status: String
    let replies: [MailReply]
    let createdAt: String
}
