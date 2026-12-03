import Foundation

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
