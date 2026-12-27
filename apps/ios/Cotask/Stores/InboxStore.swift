import Foundation
import Observation
import UserNotifications

// MARK: - API

private struct SnoozeBody: Encodable { let until: String }
private struct SubscriptionBody: Codable { let subscribed: Bool }
private struct DeviceBody: Encodable { let token, environment, bundleId: String }

extension APIClient {
    /// The inbox, newest first; with snoozed, also the snoozed rows.
    func inbox(snoozed: Bool = false) async throws -> [InboxItem] {
        try await send(.GET, "/notifications",
                       query: snoozed ? [URLQueryItem(name: "snoozed", value: "true")] : nil,
                       as: [InboxItem].self)
    }

    func inboxCount() async throws -> InboxCount {
        try await send(.GET, "/notifications/count", as: InboxCount.self)
    }

    func markNotification(id: String, read: Bool) async throws {
        try await sendNoContent(.POST, "/notifications/\(id)/\(read ? "read" : "unread")")
    }

    /// Deletes a row; new activity of its task brings it back.
    func archiveNotification(id: String) async throws {
        try await sendNoContent(.POST, "/notifications/\(id)/archive")
    }

    /// Hides a row until a time; nil ends the snooze.
    func snoozeNotification(id: String, until: Date?) async throws {
        let value = until.map { ISO8601DateFormatter().string(from: $0) } ?? ""
        try await sendNoContent(.POST, "/notifications/\(id)/snooze", body: SnoozeBody(until: value))
    }

    func readAllNotifications() async throws {
        try await sendNoContent(.POST, "/notifications/read-all")
    }

    func archiveReadNotifications() async throws {
        try await sendNoContent(.POST, "/notifications/archive-read")
    }

    /// Registers the APNs token of the device for the pushes of the user.
    func registerDevice(token: String, environment: String, bundleId: String) async throws {
        try await sendNoContent(.PUT, "/devices",
                                body: DeviceBody(token: token, environment: environment, bundleId: bundleId))
    }

    func removeDevice(token: String) async throws {
        try await sendNoContent(.DELETE, "/devices/\(token)")
    }

    func setSubscribed(taskId: String, _ subscribed: Bool) async throws {
        _ = try await send(.PUT, "/tasks/\(taskId)/subscription",
                           body: SubscriptionBody(subscribed: subscribed), as: SubscriptionBody.self)
    }
}

// MARK: - Store

/// The inbox of the person in the selected team, the way Linear has it: one
/// row for each task that the person follows, with its latest activity.
@MainActor
@Observable
final class InboxStore {
    var items: [InboxItem] = []
    var showSnoozed = false
    var isLoading = false
    var errorMessage: String?
    var unread = 0 {
        didSet { if unread != oldValue { Self.setAppBadge(unread) } }
    }
    /// A task to open, from a tap on a push. The inbox opens it and clears
    /// this.
    var requestedTaskId: String?

    private let api: APIClient

    init(api: APIClient = .shared) {
        self.api = api
    }

    func reset() {
        items = []
        unread = 0
        errorMessage = nil
        requestedTaskId = nil
    }

    /// The badge of the app icon follows the unread count of the inbox. A
    /// push sets it too, from the server.
    private static func setAppBadge(_ count: Int) {
        UNUserNotificationCenter.current().setBadgeCount(count) { _ in }
    }

    /// The rows that wait for the person's decision or answer.
    var needsInput: [InboxItem] { items.filter { $0.group == .needs && !$0.isSnoozed } }

    func load() async {
        isLoading = true
        defer { isLoading = false }
        do {
            let list = try await api.inbox(snoozed: showSnoozed)
            // The snoozed rows come last.
            items = list.filter { !$0.isSnoozed } + list.filter(\.isSnoozed)
            errorMessage = nil
            recount()
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    /// Reads the badge only, for the tab bar.
    func refreshCount() async {
        if let c = try? await api.inboxCount() { unread = c.unread }
    }

    private func recount() {
        unread = items.filter { $0.isUnread && !$0.isSnoozed }.count
    }

    /// Changes the rows at once and asks the server; a failure reads them again.
    private func change(_ apply: (inout [InboxItem]) -> Void, _ call: @escaping () async throws -> Void) async {
        apply(&items)
        recount()
        do {
            try await call()
        } catch {
            errorMessage = error.localizedDescription
            await load()
        }
    }

    private static func now() -> String { ISO8601DateFormatter().string(from: Date()) }

    func setRead(_ item: InboxItem, _ read: Bool) async {
        await change({ list in
            if let i = list.firstIndex(where: { $0.id == item.id }) {
                list[i].readAt = read ? (list[i].readAt ?? Self.now()) : nil
            }
        }, { [api] in try await api.markNotification(id: item.id, read: read) })
    }

    func archive(_ item: InboxItem) async {
        await change({ $0.removeAll { $0.id == item.id } },
                     { [api] in try await api.archiveNotification(id: item.id) })
    }

    func snooze(_ item: InboxItem, until: Date?) async {
        await change({ list in
            if until != nil && !showSnoozed {
                list.removeAll { $0.id == item.id }
            } else if let i = list.firstIndex(where: { $0.id == item.id }) {
                list[i].snoozedUntil = until.map { ISO8601DateFormatter().string(from: $0) }
                list[i].readAt = nil
            }
        }, { [api] in try await api.snoozeNotification(id: item.id, until: until) })
    }

    func unsubscribe(_ item: InboxItem) async {
        await change({ $0.removeAll { $0.taskId == item.taskId } },
                     { [api] in try await api.setSubscribed(taskId: item.taskId, false) })
    }

    func readAll() async {
        await change({ list in
            for i in list.indices where list[i].readAt == nil && !list[i].isSnoozed {
                list[i].readAt = Self.now()
            }
        }, { [api] in try await api.readAllNotifications() })
    }

    func archiveRead() async {
        await change({ $0.removeAll { $0.readAt != nil && !$0.isSnoozed } },
                     { [api] in try await api.archiveReadNotifications() })
    }

    /// The times a row can be snoozed to, as Linear offers them.
    static func snoozeOptions(now: Date = Date()) -> [SnoozeOption] {
        let cal = Calendar.current
        func at9(_ d: Date) -> Date { cal.date(bySettingHour: 9, minute: 0, second: 0, of: d) ?? d }
        let tomorrow = at9(cal.date(byAdding: .day, value: 1, to: now) ?? now)
        let monday = cal.nextDate(after: now, matching: DateComponents(hour: 9, weekday: 2),
                                  matchingPolicy: .nextTime) ?? tomorrow
        let month = cal.date(byAdding: .month, value: 1, to: now) ?? now
        return [
            SnoozeOption(label: "In an hour", until: now.addingTimeInterval(3600)),
            SnoozeOption(label: "Tomorrow", until: tomorrow),
            SnoozeOption(label: "Next week", until: monday),
            SnoozeOption(label: "In a month", until: month),
        ]
    }
}

/// A time that an inbox row can be snoozed to.
struct SnoozeOption: Hashable {
    let label: String
    let until: Date
}
