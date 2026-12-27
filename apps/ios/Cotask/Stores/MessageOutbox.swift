import Foundation
import Observation

/// The outbox of one person in a room or a chat session (ADR 0017), the text
/// counterpart of the channel outbox of `ChannelStore`:
///
/// - a message shows at once and is kept on the device until the server has
///   it, with a client id that makes the send idempotent;
/// - `failed` means the server surely has no message; Resend sends it again;
/// - `unknown` means the server may have it; Resend reads the receipt first
///   and sends again, with the same id, only when the server has none;
/// - a send is bound to the login and the team that started it.
@MainActor
@Observable
final class MessageOutbox {
    enum Kind: String { case room = "RoomOutbox", chat = "ChatOutbox" }

    /// Sends a message once; returns when the server kept it.
    typealias Send = (_ id: UUID, _ text: String, _ sessionID: UUID) async throws -> Void
    /// Whether the server has the message of a client id.
    typealias Receipt = (_ id: UUID, _ sessionID: UUID) async throws -> Bool

    private(set) var pending: [PendingMessage] = []
    var errorMessage: String?
    /// The current login expired during a send.
    private(set) var sessionExpired = false

    var isSending: Bool { pending.contains { $0.status == .sending } }

    private let api: APIClient
    private let directory: URL
    private let sendMessage: Send
    private let receipt: Receipt
    private let onAccepted: () async -> Void

    init(kind: Kind, userId: String, targetId: String, api: APIClient, root: URL = .applicationSupportDirectory,
         send: @escaping Send, receipt: @escaping Receipt, onAccepted: @escaping () async -> Void) {
        self.api = api
        self.sendMessage = send
        self.receipt = receipt
        self.onAccepted = onAccepted
        directory = root.appending(path: kind.rawValue).appending(component: userId).appending(component: targetId)
        do {
            let restored = try PendingMessage.restore(from: directory)
            pending = restored.messages
            if restored.hasUnreadableFiles { errorMessage = "Could not read some saved messages." }
        } catch {
            errorMessage = "Could not read saved messages."
        }
    }

    @discardableResult
    func send(_ text: String, id: UUID = UUID()) -> _Concurrency.Task<Void, Never>? {
        let item = PendingMessage(id: id, createdAt: Date(), text: text, files: [], status: .sending)
        return start(item, checkReceipt: false)
    }

    @discardableResult
    func retry(_ item: PendingMessage) -> _Concurrency.Task<Void, Never>? {
        guard let current = pending.first(where: { $0.id == item.id }), current.status != .sending else { return nil }
        return start(current, checkReceipt: current.status == .unknown)
    }

    func delete(_ item: PendingMessage) {
        guard pending.contains(where: { $0.id == item.id && $0.status != .sending }) else { return }
        remove(item.id)
    }

    /// Drops the messages whose client ids the conversation already shows.
    func reconcile(sentIDs: [String]) {
        let sent = Set(sentIDs.map { $0.lowercased() })
        for item in pending where item.status != .sending && sent.contains(item.clientID) {
            remove(item.id)
        }
    }

    private func start(_ item: PendingMessage, checkReceipt: Bool) -> _Concurrency.Task<Void, Never>? {
        var item = item
        item.text = item.text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !isSending, !item.text.isEmpty else { return nil }
        item.status = .sending
        errorMessage = nil
        if let index = pending.firstIndex(where: { $0.id == item.id }) {
            pending[index] = item
        } else {
            pending.append(item)
        }
        let sessionID = api.sessionID
        return _Concurrency.Task { await deliver(item, checkReceipt: checkReceipt, sessionID: sessionID) }
    }

    private func deliver(_ original: PendingMessage, checkReceipt: Bool, sessionID: UUID) async {
        var item = original
        var failure: PendingMessage.Status = checkReceipt ? .unknown : .failed
        do {
            try await item.save(in: directory)
            if checkReceipt, try await receipt(item.id, sessionID) {
                await accept(item)
                return
            }
            guard pending.contains(where: { $0.id == item.id }) else { return }
            failure = .unknown
            do {
                try await sendMessage(item.id, item.text, sessionID)
            } catch let error as APIError {
                if Self.surelyNotSent(error) { failure = .failed }
                throw error
            }
            await accept(item)
        } catch {
            if error as? APIError == .unauthorized, api.loginExpired { sessionExpired = true }
            guard let index = pending.firstIndex(where: { $0.id == item.id }) else { return }
            item.status = failure
            do { try await item.save(in: directory) }
            catch { errorMessage = "Could not save this message on this device." }
            pending[index] = item
        }
    }

    /// The errors after which the server surely did not keep the message.
    static func surelyNotSent(_ error: APIError) -> Bool {
        switch error {
        case .offline, .unauthorized, .forbidden, .invalidURL, .server(400, _), .server(404, _), .server(409, _), .server(413, _):
            return true
        default:
            return false
        }
    }

    private func accept(_ item: PendingMessage) async {
        remove(item.id)
        await onAccepted()
    }

    private func remove(_ id: UUID) {
        let url = directory.appending(path: id.uuidString)
        do {
            if FileManager.default.fileExists(atPath: url.path) { try FileManager.default.removeItem(at: url) }
        } catch {
            errorMessage = "Could not remove the saved copy of this message."
        }
        pending.removeAll { $0.id == id }
    }
}

extension PendingMessage {
    /// The client id that the server keeps for a room or a chat message.
    var clientID: String { id.uuidString.lowercased() }
}
