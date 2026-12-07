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
    /// The output of the running turn of the bot so far; the stream adds to it.
    var output: BotOutput?

    var isLoading = true
    var isPosting = false
    var isDeciding = false
    var isStopping = false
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
            let loaded = try await bot
            self.bot = loaded
            let next = try await events
            if next != self.events { self.events = next }
            if loaded.working {
                // The bubble is extra: a failed read keeps the channel and
                // the lines that the stream brings.
                if let fresh = try? await api.botOutput(projectId: id) {
                    // Lines that the stream brought during the read stay.
                    self.output = self.output?.merging(fresh) ?? fresh
                }
            } else {
                self.output = nil
            }
        }
        isLoading = false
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
    private func addOutput(_ data: String) {
        guard let next = try? JSONDecoder().decode(BotOutput.self, from: Data(data.utf8)) else { return }
        output = output?.merging(next) ?? next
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
                        if event == "changed" {
                            await load()
                        } else if event == "bot_output" {
                            addOutput(String(line.dropFirst("data:".count)).trimmingCharacters(in: .whitespaces))
                        }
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

    /// The server ids of the files of the next message that are uploaded
    /// already, so that a retry after a failure sends only the rest.
    private var uploaded: [UUID: String] = [:]
    /// Set while the files of a message go up.
    var isUploading = false

    /// Writes a message in the channel, with files. The files go up one
    /// after another first. Returns whether the message was sent.
    func post(_ text: String, files: [PickedFile] = []) async -> Bool {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty || !files.isEmpty, !isPosting else { return false }
        isPosting = true
        defer {
            isPosting = false
            isUploading = false
        }
        errorMessage = nil
        var ok = false
        let api = self.api
        let id = projectId
        await run {
            var ids: [String] = []
            for file in files {
                if let done = self.uploaded[file.id] {
                    ids.append(done)
                    continue
                }
                self.isUploading = true
                do {
                    let att = try await api.uploadChannelFile(
                        projectId: id, data: file.data, name: file.name, contentType: file.contentType
                    )
                    self.uploaded[file.id] = att.id
                    ids.append(att.id)
                } catch APIError.unauthorized {
                    throw APIError.unauthorized
                } catch {
                    let message = (error as? APIError)?.errorDescription ?? error.localizedDescription
                    throw ChannelUploadError(message: "\(file.name) failed to upload: \(message)")
                }
            }
            self.isUploading = false
            try await api.postChannelMessage(projectId: id, text: trimmed, fileIds: ids)
            self.uploaded = [:]
            ok = true
        }
        await load()
        return ok
    }

    func stop(jobId: String) async {
        guard !isStopping else { return }
        isStopping = true
        defer { isStopping = false }
        errorMessage = nil
        await run { try await api.stopBot(projectId: projectId, jobId: jobId) }
        await load()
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
        } catch let error as ChannelUploadError {
            errorMessage = error.message
        } catch {
            errorMessage = (error as? APIError)?.errorDescription ?? error.localizedDescription
        }
    }
}

private struct ChannelUploadError: Error {
    let message: String
}
