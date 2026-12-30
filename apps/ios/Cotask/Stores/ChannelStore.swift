import Foundation
import Observation

/// The state of the open channel of a project: its events and its bot. The
/// server tells when the channel or the bot changes; the store then reads
/// both again. A proposal changes in place when a person decides it, so the
/// store reads the whole channel, not only the new events.
@MainActor
@Observable
final class ChannelStore {
    let projectId: String
    let chatId: String?

    var events: [ChannelEvent] = []
    var bot: ProjectBot?
    /// The output of the running turn of the bot so far; the stream adds to it.
    var output: BotOutput?

    private var hasLoaded = false
    var isLoading: Bool { !hasLoaded && pending.isEmpty }
    var isDeciding = false
    var isStopping = false
    var errorMessage: String?
    var sessionExpired = false

    private let api: APIClient

    private let userId: String
    private let directory: URL

    // Keep a send in progress when the person leaves and reopens the channel.
    // Keyed by (userId, projectId, chatId ?? "home") so topic chat outboxes stay isolated.
    private static let openChannels = NSMapTable<NSString, ChannelStore>.strongToWeakObjects()

    static func open(projectId: String, userId: String, chatId: String? = nil) -> ChannelStore {
        let normalizedChat = (chatId?.isEmpty == false) ? chatId : nil
        let key = "\(userId)/\(projectId)/\(normalizedChat ?? "home")" as NSString
        if let store = openChannels.object(forKey: key) { return store }
        let store = ChannelStore(projectId: projectId, userId: userId, chatId: normalizedChat)
        openChannels.setObject(store, forKey: key)
        return store
    }

    init(projectId: String, userId: String, chatId: String? = nil, api: APIClient = .shared, root: URL = .applicationSupportDirectory) {
        self.projectId = projectId
        self.chatId = (chatId?.isEmpty == false) ? chatId : nil
        self.userId = userId
        self.api = api
        directory = PendingMessage.directory(root: root, userId: userId, projectId: projectId, chatId: self.chatId)
        do {
            let restored = try PendingMessage.restore(from: directory)
            pending = restored.messages
            if restored.hasUnreadableFiles { errorMessage = "Could not read some saved messages." }
        } catch {
            errorMessage = "Could not read saved messages."
        }
    }

    // MARK: - Reading

    func ownerWork(for event: ChannelEvent) -> OwnerWork? {
        guard event.type == "action", event.payload.str("action") == "handoff" else { return nil }
        return ownerWork(source: event.payload.int("sourceSeq"), part: event.payload.int("part"))
    }

    func ownerWork(source: Int, part: Int) -> OwnerWork? {
        // Single-issue handoffs can omit the first part number.
        let key = part > 1 ? "\(source):\(part)" : String(source)
        return bot?.ownerWork[key]
    }

    // Claims and room replies do not change the channel event stream.
    func watchOwnerWork() async {
        while !_Concurrency.Task.isCancelled {
            do {
                try await _Concurrency.Task.sleep(for: .seconds(4))
                guard events.contains(where: { $0.payload.str("action") == "handoff" || !$0.parts.isEmpty }) else { continue }
                let previous = bot
                let fresh = try await api.projectBot(projectId: projectId, chatId: chatId)
                if bot == previous, fresh != previous { bot = fresh }
            } catch APIError.unauthorized {
                sessionExpired = true
                return
            } catch {
                // Keep the last snapshot until the next successful read.
            }
        }
    }

    func load() async {
        let api = self.api
        let id = projectId
        let chat = chatId
        await run {
            async let bot = api.projectBot(projectId: id, chatId: chat)
            async let events = api.channelEvents(projectId: id, chatId: chat)
            let loaded = try await bot
            self.bot = loaded
            let next = try await events
            // A read started before the receipt can finish after it.
            guard (next.last?.seq ?? 0) >= (self.events.last?.seq ?? 0) else { return }
            for item in self.pending where next.contains(where: { self.matches($0, item) }) {
                self.remove(item)
            }
            if next != self.events { self.events = next }
            if loaded.working {
                // The bubble is extra: a failed read keeps the channel and
                // the lines that the stream brings.
                if var fresh = try? await api.botOutput(projectId: id, chatId: chat) {
                    if fresh.chatId == nil, let chat {
                        fresh.chatId = chat
                    }
                    if (fresh.chatId ?? "") == (chat ?? "") {
                        // Lines that the stream brought during the read stay.
                        self.output = self.output?.merging(fresh) ?? fresh
                    }
                }
            } else {
                self.output = nil
            }
        }
        hasLoaded = true
    }

    /// Whether the running turn wrote its final record: a reply or "nothing
    /// to do" after the last start of a turn. The record then replaces the
    /// bubble at once, before the bot reads as idle.
    var turnReplied: Bool {
        for event in events.reversed() {
            if event.type == "turn_started" { return false }
            if event.type == "quiet" || (event.type == "message" && event.payload.str("by") == "bot") { return true }
        }
        return false
    }

    /// The lines of the loading bubble, or nil when no turn runs.
    var workingLines: [BotOutputLine]? {
        guard let bot, bot.working, !turnReplied else { return nil }
        guard let output, output.jobId == bot.jobId else { return [] }
        return output.lines
    }

    /// Adds the output of a turn that the stream brought.
    func addOutput(_ data: String) {
        guard let next = try? JSONDecoder().decode(BotOutput.self, from: Data(data.utf8)) else { return }
        guard (next.chatId ?? "") == (chatId ?? "") else { return }
        output = output?.merging(next) ?? next
    }

    /// Listens to the change notifications of the channel until the calling
    /// task is cancelled (ADR 0017). A reconnect reads the channel again.
    func listen() async {
        let api = self.api
        let id = projectId
        let end = await StreamConnection(
            api: api,
            request: { try await api.channelStreamRequest(projectId: id) },
            resync: { await self.load() },
            onEvent: { event, data in
                if event == "changed" {
                    await self.load()
                } else if event == "bot_output" {
                    self.addOutput(data)
                }
            }
        ).run()
        if end == .expired { sessionExpired = true }
    }

    // MARK: - Acting

    private(set) var pending: [PendingMessage] = []
    var isPosting: Bool { pending.contains { $0.status == .sending } }

    @discardableResult
    func send(_ text: String, files: [PickedFile], replyTo: Int? = nil, replyPart: Int? = nil, id: UUID = UUID()) -> _Concurrency.Task<Void, Never>? {
        let item = PendingMessage(id: id, createdAt: Date(), text: text, files: files, status: .sending, replyTo: replyTo, replyPart: replyPart)
        return start(item, checkReceipt: false)
    }

    @discardableResult
    func retry(_ item: PendingMessage) -> _Concurrency.Task<Void, Never>? {
        guard let current = pending.first(where: { $0.id == item.id }), current.status != .sending else { return nil }
        return start(item, checkReceipt: current.status == .unknown)
    }

    private func start(_ item: PendingMessage, checkReceipt: Bool) -> _Concurrency.Task<Void, Never>? {
        var item = item
        item.text = item.text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !isPosting, !item.text.isEmpty || !item.files.isEmpty else { return nil }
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
            guard stillPending(item) else { remove(item); return }
            if checkReceipt {
                if let event = try await api.channelReceipt(projectId: projectId, id: item.id, chatId: chatId, sessionID: sessionID) {
                    try accept(event, for: item)
                    return
                }
                guard stillPending(item) else { return }
            }
            failure = .failed
            var ids: [String] = []
            for file in item.files {
                if let id = item.uploaded[file.id] {
                    ids.append(id)
                    continue
                }
                let attachment = try await api.uploadChannelFile(
                    projectId: projectId, data: file.data, name: file.name,
                    contentType: file.contentType, sessionID: sessionID
                )
                item.uploaded[file.id] = attachment.id
                ids.append(attachment.id)
            }
            guard stillPending(item) else { return }
            failure = .unknown
            let event: ChannelEvent
            do {
                event = try await api.postChannelMessage(
                    projectId: projectId, id: item.id, text: item.text, fileIds: ids, replyTo: item.replyTo, replyPart: item.replyPart, chatId: chatId, sessionID: sessionID
                )
            } catch let error as APIError {
                switch error {
                case .offline, .unauthorized, .forbidden, .server(400, _), .server(404, _), .server(413, _):
                    failure = .failed
                default: break
                }
                throw error
            }
            try accept(event, for: item)
            await load()
        } catch {
            if error as? APIError == .unauthorized { sessionExpired = true }
            guard stillPending(item) else { return }
            item.status = failure
            do { try await item.save(in: directory) }
            catch { errorMessage = "Could not save this message on this device." }
            guard let index = pending.firstIndex(where: { $0.id == item.id }) else { remove(item); return }
            pending[index] = item
        }
    }

    private func stillPending(_ item: PendingMessage) -> Bool {
        pending.contains { $0.id == item.id }
    }

    private func matches(_ event: ChannelEvent, _ item: PendingMessage) -> Bool {
        event.type == "message" && event.payload.str("userId") == userId &&
            event.payload.str("clientId") == item.id.uuidString
    }

    private func accept(_ event: ChannelEvent, for item: PendingMessage) throws {
        guard matches(event, item) else { throw APIError.unknown }
        if !events.contains(where: { $0.seq == event.seq }) {
            events.append(event)
            events.sort { $0.seq < $1.seq }
        }
        remove(item)
    }

    func delete(_ item: PendingMessage) {
        guard pending.contains(where: { $0.id == item.id && $0.status != .sending }) else { return }
        remove(item)
    }

    private func remove(_ item: PendingMessage) {
        let url = directory.appending(path: item.id.uuidString)
        do {
            if FileManager.default.fileExists(atPath: url.path) { try FileManager.default.removeItem(at: url) }
        } catch {
            errorMessage = "Could not remove the saved copy of this message."
        }
        pending.removeAll { $0.id == item.id }
    }

    func stop(jobId: String) async {
        guard !isStopping else { return }
        isStopping = true
        defer { isStopping = false }
        errorMessage = nil
        await run { try await api.stopBot(projectId: projectId, jobId: jobId, chatId: chatId) }
        await load()
    }

    func choose(seq: Int, part: Int, target: String) async {
        guard !isDeciding else { return }
        isDeciding = true
        defer { isDeciding = false }
        errorMessage = nil
        await run {
            try await api.chooseDestination(projectId: projectId, seq: seq, part: part, target: target)
        }
        // A timeout can occur after the server committed the choice.
        await load()
        if let result = events.first(where: { $0.seq == seq })?.parts.first(where: { $0.part == part }),
           result.handling != "pending" {
            errorMessage = nil
        }
    }

    /// Applies or dismisses a proposal of the bot. Returns whether it worked.
    func decide(seq: Int, apply: Bool) async -> Bool {
        guard !isDeciding else { return false }
        isDeciding = true
        defer { isDeciding = false }
        var ok = false
        let api = self.api
        let id = projectId
        await run {
            if apply {
                try await api.applyProposal(projectId: id, seq: seq)
            } else {
                try await api.dismissProposal(projectId: id, seq: seq)
            }
            ok = true
        }
        await load()
        return ok
    }

    func answerAsk(_ answers: [QuestionAnswerInput]) async {
        guard !isDeciding else { return }
        isDeciding = true
        defer { isDeciding = false }
        errorMessage = nil
        await run {
            try await api.answerBotAsk(projectId: projectId, answers: answers, chatId: chatId)
        }
        await load()
    }

    func startFreshSession() async {
        guard !isDeciding else { return }
        isDeciding = true
        defer { isDeciding = false }
        errorMessage = nil
        await run {
            try await api.newBotChat(projectId: projectId, chatId: chatId)
        }
        await load()
    }

    func forgetWork() async {
        guard !isDeciding else { return }
        isDeciding = true
        defer { isDeciding = false }
        errorMessage = nil
        await run {
            try await api.forgetBotWork(projectId: projectId, chatId: chatId)
        }
        await load()
    }

    private func run(_ block: () async throws -> Void) async {
        do {
            try await block()
        } catch APIError.unauthorized {
            sessionExpired = true
        } catch is CancellationError {
            return
        } catch {
            errorMessage = (error as? APIError)?.errorDescription ?? error.localizedDescription
        }
    }
}
