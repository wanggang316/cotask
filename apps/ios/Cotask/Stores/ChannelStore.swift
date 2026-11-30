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

    var events: [ChannelEvent] = []
    var bot: ProjectBot?

    var isLoading = true
    var isPosting = false
    var isDeciding = false
    var errorMessage: String?
    var sessionExpired = false

    private let api: APIClient

    init(projectId: String, api: APIClient = .shared) {
        self.projectId = projectId
        self.api = api
    }

    // MARK: - Reading

    func load() async {
        let api = self.api
        let id = projectId
        await run {
            async let bot = api.projectBot(projectId: id)
            async let events = api.channelEvents(projectId: id)
            self.bot = try await bot
            let next = try await events
            if next != self.events { self.events = next }
        }
        isLoading = false
    }

    /// Listens to the change notifications of the channel until the calling
    /// task is cancelled. A lost connection is opened again after a pause.
    func listen() async {
        while !_Concurrency.Task.isCancelled {
            do {
                let request = try await api.channelStreamRequest(projectId: projectId)
                let (bytes, response) = try await URLSession.shared.bytes(for: request)
                if let http = response as? HTTPURLResponse, http.statusCode == 401 {
                    sessionExpired = true
                    return
                }
                var event = ""
                for try await line in bytes.lines {
                    if _Concurrency.Task.isCancelled { return }
                    if line.hasPrefix("event:") {
                        event = line.dropFirst("event:".count).trimmingCharacters(in: .whitespaces)
                    } else if line.hasPrefix("data:") {
                        if event == "changed" { await load() }
                        event = ""
                    }
                }
            } catch {
                if _Concurrency.Task.isCancelled { return }
            }
            // Read again what changed while the stream was closed.
            try? await _Concurrency.Task.sleep(for: .seconds(3))
            if _Concurrency.Task.isCancelled { return }
            await load()
        }
    }

    // MARK: - Acting

    /// Writes a message in the channel. Returns whether it was sent.
    func post(_ text: String) async -> Bool {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty, !isPosting else { return false }
        isPosting = true
        defer { isPosting = false }
        var ok = false
        let api = self.api
        let id = projectId
        await run {
            try await api.postChannelMessage(projectId: id, text: trimmed)
            ok = true
        }
        await load()
        return ok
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

    private func run(_ block: () async throws -> Void) async {
        do {
            try await block()
        } catch APIError.unauthorized {
            sessionExpired = true
        } catch {
            errorMessage = (error as? APIError)?.errorDescription ?? error.localizedDescription
        }
    }
}
