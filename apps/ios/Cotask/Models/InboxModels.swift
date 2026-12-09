import SwiftUI

/// Who made the activity of an inbox row: a person, an agent, or the system
/// (a workflow, GitHub).
struct InboxActor: Decodable, Hashable {
    let kind: String   // user | agent | system
    let id: String
    let name: String
    let avatarUrl: String?
    /// The provider of the runtime of an agent.
    let provider: String?
}

/// The task of an inbox row.
struct InboxTask: Decodable, Hashable {
    let id: String
    let identifier: String
    let title: String
    let status: TaskStatus
    let state: String
    let priority: Int
    let projectId: String?
    /// What the agents of the task are doing; the inbox groups by it.
    let roomStatus: RoomStatus

    enum CodingKeys: String, CodingKey {
        case id, identifier, title, status, state, priority, projectId, roomStatus
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        identifier = try c.decode(String.self, forKey: .identifier)
        title = try c.decode(String.self, forKey: .title)
        status = try c.decode(TaskStatus.self, forKey: .status)
        state = try c.decode(String.self, forKey: .state)
        priority = try c.decode(Int.self, forKey: .priority)
        projectId = try c.decodeIfPresent(String.self, forKey: .projectId)
        // An older server sends none; an unknown value reads as idle.
        roomStatus = (try? c.decode(RoomStatus.self, forKey: .roomStatus)) ?? .idle
    }
}

/// The groups of the inbox, by what the agents of a task are doing, in the
/// order the inbox shows them: what waits for the person first, then what
/// agents work on, then what nobody works on, then what is closed.
enum InboxGroup: String, CaseIterable, Identifiable {
    case needs, working, idle, done

    var id: String { rawValue }

    var title: String {
        switch self {
        case .needs: return "Needs you"
        case .working: return "Working"
        case .idle: return "Idle"
        case .done: return "Done"
        }
    }

    var symbol: String {
        switch self {
        case .needs: return "exclamationmark.circle.fill"
        case .working: return "circle.inset.filled"
        case .idle: return "circle"
        case .done: return "checkmark.circle.fill"
        }
    }

    var color: Color {
        switch self {
        case .needs: return Theme.roomStatus(.needsInput)
        case .working: return Theme.roomStatus(.working)
        case .idle: return Theme.roomStatus(.idle)
        case .done: return Theme.roomStatus(.done)
        }
    }
}

/// One row of the inbox: the latest activity of a task that the person
/// follows. A task has one row; new activity updates it and makes it unread.
struct InboxItem: Decodable, Identifiable, Hashable {
    let id: String
    let taskId: String
    /// needs_input | comment | assigned | completed | canceled | pull_request | subtask
    let type: String
    let actor: InboxActor
    let text: String
    let task: InboxTask
    let createdAt: String
    let sortAt: String
    var snoozedUntil: String?
    var readAt: String?

    var isUnread: Bool { readAt == nil }

    /// The inbox group of the row, by the status of the task's agents.
    var group: InboxGroup {
        if task.status == .done || task.status == .canceled || task.roomStatus == .done { return .done }
        switch task.roomStatus {
        case .needsInput, .error: return .needs
        case .working: return .working
        default: return .idle
        }
    }
    var isSnoozed: Bool { snoozedUntil != nil }

    /// What happened, as the second line of a row says it: who did what.
    var summary: String {
        let who = actor.name.isEmpty ? "Someone" : actor.name
        switch type {
        case "needs_input":
            return text.isEmpty ? "\(who) needs your input" : "\(who) needs your input: \(text)"
        case "assigned":
            return "\(who) assigned the issue to you"
        case "completed":
            return "Marked as \(text.isEmpty ? "Done" : text) by \(who)"
        case "canceled":
            return "Marked as \(text.isEmpty ? "Canceled" : text) by \(who)"
        case "pull_request":
            return "\(who) \(text)"
        case "subtask":
            return "Sub-issue \(text)"
        default:
            return text.isEmpty ? "\(who) commented" : "\(who) commented: \(text)"
        }
    }
}

/// The badge of the inbox.
struct InboxCount: Decodable, Equatable {
    let unread: Int
    let needsInput: Int
}
