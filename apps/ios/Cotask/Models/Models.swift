import Foundation

// MARK: - Enums

/// Linear-style workflow state. Raw values mirror the backend JSON contract.
enum TaskStatus: String, Codable, CaseIterable, Identifiable, Hashable {
    case backlog
    case todo
    case inProgress = "in_progress"
    case done
    case canceled

    var id: String { rawValue }

    var title: String {
        switch self {
        case .backlog: return "Backlog"
        case .todo: return "Todo"
        case .inProgress: return "In Progress"
        case .done: return "Done"
        case .canceled: return "Canceled"
        }
    }

    /// SF Symbol used in lists/detail to represent the status.
    var symbolName: String {
        switch self {
        case .backlog: return "circle.dashed"
        case .todo: return "circle"
        case .inProgress: return "circle.bottomhalf.filled"
        case .done: return "checkmark.circle.fill"
        case .canceled: return "xmark.circle"
        }
    }

    var isTerminal: Bool { self == .done || self == .canceled }
}

/// Priority follows Linear's 0..4 scale.
enum Priority: Int, Codable, CaseIterable, Identifiable, Hashable {
    case none = 0
    case low = 1
    case medium = 2
    case high = 3
    case urgent = 4

    var id: Int { rawValue }

    var title: String {
        switch self {
        case .none: return "No priority"
        case .low: return "Low"
        case .medium: return "Medium"
        case .high: return "High"
        case .urgent: return "Urgent"
        }
    }

    /// SF Symbol used to represent the priority level.
    var symbolName: String {
        switch self {
        case .none: return "minus"
        case .low: return "cellularbars"
        case .medium: return "cellularbars"
        case .high: return "cellularbars"
        case .urgent: return "exclamationmark.triangle.fill"
        }
    }
}

enum ProjectStatus: String, Codable, Hashable {
    case active
    case archived
}

/// How merged pull requests affect tasks of a project.
enum PRMergePolicy: String, Codable, CaseIterable, Identifiable, Hashable {
    case done = "done"
    case wakeOwner = "wake_owner"
    case none = "none"

    var id: String { rawValue }

    var title: String {
        switch self {
        case .done: return "Move to Done"
        case .wakeOwner: return "Wake owner"
        case .none: return "Keep open"
        }
    }
}

// MARK: - Domain types

struct User: Codable, Identifiable, Hashable {
    let id: String
    let email: String
    let name: String
    /// The avatar of the user: the one set in the settings, else the
    /// picture of the Google account.
    let avatarUrl: String?
    let createdAt: String
    let updatedAt: String
}

/// The role of a member in a team.
enum TeamRole: String, Codable, Hashable {
    case owner, admin, member

    var title: String {
        switch self {
        case .owner: return "Owner"
        case .admin: return "Admin"
        case .member: return "Member"
        }
    }
}

/// A team is the tenant: it holds projects, labels and tasks. The user sees
/// the data of the selected team only.
struct Team: Codable, Identifiable, Hashable {
    let id: String
    let name: String
    let slug: String
    let createdAt: String
    let updatedAt: String
    /// The role of the caller. Set in the list of the caller's teams.
    let role: TeamRole?
}

struct Project: Codable, Identifiable, Hashable {
    let id: String
    let key: String
    let name: String
    let description: String
    let color: String
    let icon: String
    let status: ProjectStatus
    let taskCounter: Int
    /// The agent that owns the tasks of the project.
    let ownerAgentId: String?
    /// Whether the owner can move a task out of a state that it handles.
    let ownerMayMerge: Bool?
    /// The agent that manages the project from its channel (ADR 0015).
    let botAgentId: String?
    /// The git repository of the project, e.g. https://github.com/owner/name.
    /// A machine without a path of its own for it clones it. Empty: none.
    let repoUrl: String?
    /// The base branch of repoUrl; empty is the default branch of the remote.
    let repoBranch: String?
    /// How merged pull requests affect tasks of this project.
    let prMergePolicy: PRMergePolicy?
    let position: Double
    let createdAt: String
    let updatedAt: String
    /// The latest of updatedAt, of the update of one of the tasks of the
    /// project and of an event of its channel. Older servers leave it out.
    let lastActivityAt: String?
    /// The raw status of the bot of the project; nil when it has no bot.
    /// The projects stream changes it in place.
    var botStatus: String?

    var isArchived: Bool { status == .archived }
    var effectivePRMergePolicy: PRMergePolicy { prMergePolicy ?? .done }

    /// What the bot of the project does; nil when it has no bot. An unknown
    /// value of a newer server is idle.
    var bot: BotStatus? {
        botStatus.map { BotStatus(rawValue: $0) ?? .idle }
    }

    /// When something last happened in the project, e.g. "5 min. ago".
    var lastActivityDisplay: String {
        DateFormatting.relative(from: lastActivityAt ?? updatedAt) ?? ""
    }
}

struct Label: Codable, Identifiable, Hashable {
    let id: String
    let name: String
    let color: String
    let createdAt: String
}

/// What the bot of a project does. The server derives it from the state of
/// the bot.
enum BotStatus: String, Codable, Hashable {
    case idle, working, needsInput = "needs_input", error

    var title: String {
        switch self {
        case .idle: return "Idle"
        case .working: return "Working"
        case .needsInput: return "Waiting for a person"
        case .error: return "Error"
        }
    }
}

/// The status of a task's room: whether agents work on it, and whether it
/// waits for a person. The server derives it.
enum RoomStatus: String, Codable, Hashable {
    case idle, working, waiting, needsInput = "needs_input", error, done

    var title: String {
        switch self {
        case .idle: return "Idle"
        case .working: return "Working"
        case .waiting: return "Waiting"
        case .needsInput: return "Needs input"
        case .error: return "Error"
        case .done: return "Done"
        }
    }
}

/// One structured decision question asked by a bot or task owner.
struct StructuredQuestion: Decodable, Hashable, Identifiable {
    let id: String
    let question: String
    let options: [String]
    let recommended: Int
    let multi: Bool
    let answer: [String]
    let answeredBy: String
    let answeredAt: String

    enum CodingKeys: String, CodingKey {
        case id, question, options, recommended, multi, answer, answeredBy, answeredAt
    }

    init(
        id: String,
        question: String,
        options: [String],
        recommended: Int = -1,
        multi: Bool = false,
        answer: [String] = [],
        answeredBy: String = "",
        answeredAt: String = ""
    ) {
        self.id = id
        self.question = question
        self.options = options
        self.recommended = recommended
        self.multi = multi
        self.answer = answer
        self.answeredBy = answeredBy
        self.answeredAt = answeredAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = (try? c.decodeIfPresent(String.self, forKey: .id)) ?? ""
        question = (try? c.decodeIfPresent(String.self, forKey: .question)) ?? ""
        options = ((try? c.decodeIfPresent([String].self, forKey: .options)) ?? nil) ?? []
        recommended = (try? c.decodeIfPresent(Int.self, forKey: .recommended)) ?? -1
        multi = (try? c.decodeIfPresent(Bool.self, forKey: .multi)) ?? false
        answer = ((try? c.decodeIfPresent([String].self, forKey: .answer)) ?? nil) ?? []
        answeredBy = (try? c.decodeIfPresent(String.self, forKey: .answeredBy)) ?? ""
        answeredAt = (try? c.decodeIfPresent(String.self, forKey: .answeredAt)) ?? ""
    }
}

struct QuestionAnswerInput: Encodable, Hashable {
    let questionId: String
    let values: [String]
}

struct Task: Decodable, Identifiable, Hashable {
    let id: String
    let number: Int
    let identifier: String
    let title: String
    let description: String
    let version: Int
    let doneMeans: String
    let waitingNote: String
    let waitingSince: String?
    let closeReason: String
    /// The category of the task's state.
    let status: TaskStatus
    /// The state of the task in its project; nil without a project.
    let stateId: String?
    /// The name of the state in the task's project; empty without a project.
    let state: String
    /// The parent task of a sub-task.
    let parentId: String?
    /// What a person must know about the task's room.
    let roomStatus: RoomStatus
    let roomDetail: String
    let priority: Priority
    let projectId: String?
    let assigneeId: String?
    /// The agent directly assigned to execute this task outside a workflow.
    let assigneeAgentId: String?
    /// Task-level override for PR merge behavior; nil inherits project policy.
    let closeOnMerge: Bool?
    let estimate: Int?
    let dueDate: String?
    let position: Double
    let labels: [Label]
    /// The pull requests of the task, the newest first.
    let pullRequests: [PullRequest]
    /// The user who created the task; nil when an agent or a schedule did.
    let createdBy: String?
    let createdAt: String
    let updatedAt: String
    let completedAt: String?

    /// Status decoded defensively: unknown raw values fall back to `.backlog`
    /// so a new backend status never crashes the client.
    enum CodingKeys: String, CodingKey {
        case id, number, identifier, title, description, version, doneMeans, waitingNote, waitingSince, closeReason, status, priority
        case stateId, state, parentId, roomStatus, roomDetail
        case projectId, assigneeId, assigneeAgentId, closeOnMerge, estimate, dueDate, position, labels, pullRequests
        case createdBy, createdAt, updatedAt, completedAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        number = try c.decode(Int.self, forKey: .number)
        identifier = try c.decode(String.self, forKey: .identifier)
        title = try c.decode(String.self, forKey: .title)
        description = try c.decodeIfPresent(String.self, forKey: .description) ?? ""
        version = (try? c.decodeIfPresent(Int.self, forKey: .version)) ?? 1
        doneMeans = (try? c.decodeIfPresent(String.self, forKey: .doneMeans)) ?? ""
        waitingNote = (try? c.decodeIfPresent(String.self, forKey: .waitingNote)) ?? ""
        waitingSince = (try? c.decodeIfPresent(String.self, forKey: .waitingSince)) ?? nil
        closeReason = (try? c.decodeIfPresent(String.self, forKey: .closeReason)) ?? ""
        status = (try? c.decode(TaskStatus.self, forKey: .status)) ?? .backlog
        // Absent on an older server; unknown values fall back to idle.
        state = (try? c.decodeIfPresent(String.self, forKey: .state)) ?? ""
        stateId = (try? c.decodeIfPresent(String.self, forKey: .stateId)) ?? nil
        parentId = (try? c.decodeIfPresent(String.self, forKey: .parentId)) ?? nil
        roomStatus = (try? c.decode(RoomStatus.self, forKey: .roomStatus)) ?? .idle
        roomDetail = (try? c.decodeIfPresent(String.self, forKey: .roomDetail)) ?? ""
        priority = (try? c.decode(Priority.self, forKey: .priority)) ?? .none
        projectId = try c.decodeIfPresent(String.self, forKey: .projectId)
        assigneeId = try c.decodeIfPresent(String.self, forKey: .assigneeId)
        assigneeAgentId = (try? c.decodeIfPresent(String.self, forKey: .assigneeAgentId)) ?? nil
        closeOnMerge = (try? c.decodeIfPresent(Bool.self, forKey: .closeOnMerge)) ?? nil
        estimate = try c.decodeIfPresent(Int.self, forKey: .estimate)
        dueDate = try c.decodeIfPresent(String.self, forKey: .dueDate)
        position = try c.decodeIfPresent(Double.self, forKey: .position) ?? 0
        labels = try c.decodeIfPresent([Label].self, forKey: .labels) ?? []
        pullRequests = ((try? c.decodeIfPresent([PullRequest].self, forKey: .pullRequests)) ?? nil) ?? []
        createdBy = (try? c.decodeIfPresent(String.self, forKey: .createdBy)) ?? nil
        createdAt = try c.decodeIfPresent(String.self, forKey: .createdAt) ?? ""
        updatedAt = try c.decodeIfPresent(String.self, forKey: .updatedAt) ?? ""
        completedAt = try c.decodeIfPresent(String.self, forKey: .completedAt)
    }
}

// MARK: - Auth payloads

struct AuthResponse: Codable {
    let token: String
    let user: User
}

struct AuthStatus: Codable {
    let initialized: Bool
}

/// The Google sign-in of the server. The server has none when it is off.
struct GoogleConfig: Codable {
    let clientId: String
}

// MARK: - Request payloads

struct GoogleSignInRequest: Encodable {
    let idToken: String
}

struct RegisterRequest: Encodable {
    let email: String
    let password: String
    let name: String
}

struct LoginRequest: Encodable {
    let email: String
    let password: String
}

struct TaskCreateRequest: Encodable {
    var title: String
    var description: String
    var status: String
    /// A state of the project. It wins over status.
    var stateId: String? = nil
    var priority: Int
    var projectId: String?
    /// The parent task; the new task is a sub-task of it.
    var parentId: String? = nil
    var assigneeId: String?
    var assigneeAgentId: String? = nil
    var closeOnMerge: Bool? = nil
    var estimate: Int?
    var dueDate: String?
    var labelIds: [String]
}

struct ProjectCreateRequest: Encodable {
    var key: String
    var name: String
    var description: String
    var color: String
    var icon: String
    /// owner/name on GitHub, an https or an ssh URL; empty for none.
    var repoUrl: String = ""
    var prMergePolicy: String? = nil
}

// MARK: - Helpers

extension Task {
    /// A short, human friendly due-date string from the RFC3339 timestamp.
    var dueDateDisplay: String? {
        guard let dueDate else { return nil }
        return DateFormatting.shortDate(from: dueDate)
    }

    var createdAtDisplay: String { DateFormatting.shortDate(from: createdAt) ?? createdAt }
    var updatedAtDisplay: String { DateFormatting.shortDate(from: updatedAt) ?? updatedAt }
}

/// Best-effort RFC3339 parsing used only for display; the wire format stays a String.
enum DateFormatting {
    private static let isoFractional: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    private static let iso: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f
    }()

    private static let display: DateFormatter = {
        let f = DateFormatter()
        f.dateStyle = .medium
        f.timeStyle = .none
        f.locale = Locale.current
        return f
    }()

    /// A day without a time, such as a due date: "2026-12-16".
    private static let day: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withFullDate]
        f.timeZone = .current
        return f
    }()

    static func date(from string: String) -> Date? {
        isoFractional.date(from: string) ?? iso.date(from: string) ?? day.date(from: string)
    }

    static func shortDate(from string: String) -> String? {
        guard let d = date(from: string) else { return nil }
        return display.string(from: d)
    }

    private static let relativeFormatter: RelativeDateTimeFormatter = {
        let f = RelativeDateTimeFormatter()
        f.unitsStyle = .short
        f.dateTimeStyle = .named
        return f
    }()

    /// The time from now, e.g. "5 min. ago" or "yesterday".
    static func relative(from string: String) -> String? {
        guard let d = date(from: string) else { return nil }
        if abs(d.timeIntervalSinceNow) < 60 { return "just now" }
        return relativeFormatter.localizedString(for: d, relativeTo: Date())
    }
}
