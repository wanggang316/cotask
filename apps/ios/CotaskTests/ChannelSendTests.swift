import XCTest
@testable import Cotask

@MainActor
final class ChannelSendTests: XCTestCase {
    private let root = URL.temporaryDirectory.appending(path: UUID().uuidString)
    private let file = PickedFile(data: Data([1, 2]), name: "spec.txt", contentType: "text/plain")
    private let path = "/api/projects/p/channel"
    private let id = UUID()
    private let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)

    override func setUp() async throws {
        await api.setToken("first")
    }

    private func store(_ user: String = "u", project: String = "p", chatId: String? = nil) -> ChannelStore {
        return ChannelStore(projectId: project, userId: user, chatId: chatId, api: api, root: root)
    }

    func testTopicChatOutboxIsIsolatedFromHomeChannel() async throws {
        script(.init(0, error: .timedOut))
        let topic1 = store(chatId: "chat-alpha")
        let send = try XCTUnwrap(topic1.send("Topic note", files: [], id: id))
        await send.value

        XCTAssertEqual(topic1.pending.count, 1)
        XCTAssertTrue(store(chatId: nil).pending.isEmpty, "Home channel must not see topic chat pending items")
        XCTAssertTrue(store(chatId: "chat-beta").pending.isEmpty, "Other topic chat must not see chat-alpha pending items")

        let reopenedTopic1 = store(chatId: "chat-alpha")
        XCTAssertEqual(reopenedTopic1.pending.map(\.text), ["Topic note"])
    }

    func testDecodeSlice4Models() throws {
        let settingsJSON = #"{"projectId":"p1","codeWorkMode":"direct","askMode":"chat","defaultModel":"m1","defaultThinkingLevel":"high"}"#
        let settings = try JSONDecoder().decode(BotSettings.self, from: Data(settingsJSON.utf8))
        XCTAssertEqual(settings.codeWorkMode, "direct")
        XCTAssertEqual(settings.askMode, "chat")
        XCTAssertEqual(settings.defaultModel, "m1")

        let chatJSON = #"{"id":"c1","projectId":"p1","title":"Release","status":"open","resultsTo":"channel","lastAsk":"ship?","lastSaid":"ready","updatedAt":"2026-04-01T00:00:00Z"}"#
        let chat = try JSONDecoder().decode(BotChat.self, from: Data(chatJSON.utf8))
        XCTAssertEqual(chat.title, "Release")
        XCTAssertEqual(chat.resultsTo, "channel")

        let sugJSON = #"{"id":"s1","projectId":"p1","dedupeKey":"flaky-ci","title":"Fix flaky CI","rationale":"20% failure","status":"open","createdAt":"2026-04-01T00:00:00Z"}"#
        let sug = try JSONDecoder().decode(BotSuggestion.self, from: Data(sugJSON.utf8))
        XCTAssertEqual(sug.dedupeKey, "flaky-ci")
        XCTAssertEqual(sug.status, "open")

        let mailJSON = #"{"id":"m1","teamId":"t1","kind":"handoff","fromRole":"bot","subject":"API v2","body":"Migrate","status":"open","replies":[],"createdAt":"2026-04-01T00:00:00Z"}"#
        let mail = try JSONDecoder().decode(AgentMail.self, from: Data(mailJSON.utf8))
        XCTAssertEqual(mail.kind, "handoff")
        XCTAssertEqual(mail.subject, "API v2")
    }

    private func script(_ response: StubURLProtocol.Reply) {
        StubURLProtocol.script(stream: [], projects: .init(200), replies: [
            path + "/messages/" + id.uuidString: response,
            path + "/files": .init(503),
            path: .init(200, "[\(event)]"),
            "/api/projects/p/bot": .init(200, #"{"agentId":"a","status":"error"}"#)
        ])
    }

    private var event: String {
        #"{"seq":1,"type":"message","payload":{"userId":"u","clientId":"\#(id.uuidString)","text":"Hello"}}"#
    }

    func testPendingReplyKeepsFirstPart() async throws {
        let raw = #"{"seq":9,"type":"message","payload":{"by":"user","text":"Index. Search."}}"#
        let source = try JSONDecoder().decode(ChannelEvent.self, from: Data(raw.utf8))
        script(.init(0, error: .timedOut))
        let first = store()
        let send = try XCTUnwrap(first.send("Index only", files: [], replyTo: source.seq, replyPart: source.pendingReplyPart))
        await send.value
        let restored = try XCTUnwrap(store().pending.first)
        XCTAssertEqual(restored.replyTo, 9)
        XCTAssertEqual(restored.replyPart, 1)
    }

    func testReplySurvivesRelaunch() async throws {
        script(.init(0, error: .timedOut))
        let first = store()
        let send = try XCTUnwrap(first.send("CSV", files: [], replyTo: 9, replyPart: 2, id: id))
        await send.value
        let reopened = store()
        let item = try XCTUnwrap(reopened.pending.first)
        XCTAssertEqual(item.replyTo, 9)
        XCTAssertEqual(item.replyPart, 2)
        let receipt = #"{"accepted":true,"event":\#(event)}"#
        let messagePath = path + "/messages/" + id.uuidString
        StubURLProtocol.script(stream: [], projects: .init(200), replies: [
            path: .init(200, "[\(event)]"), "/api/projects/p/bot": .init(200, "{}")
        ]) { request in
            guard request.url?.path == messagePath else { return nil }
            if request.httpMethod == "GET" { return .init(200, #"{"accepted":false}"#) }
            var data = request.httpBody
            if let stream = request.httpBodyStream {
                stream.open()
                defer { stream.close() }
                var bytes = [UInt8](repeating: 0, count: 4096)
                let count = stream.read(&bytes, maxLength: 4096)
                data = Data(bytes.prefix(max(0, count)))
            }
            let body = try? JSONSerialization.jsonObject(with: data ?? Data()) as? [String: Any]
            let quote = body?["replyTo"] as? [String: Any]
            XCTAssertEqual(quote?["projectId"] as? String, "p")
            XCTAssertEqual(quote?["seq"] as? Int, 9)
            XCTAssertEqual(quote?["part"] as? Int, 2)
            return .init(200, receipt)
        }
        let retry = try XCTUnwrap(reopened.retry(item))
        await retry.value
        XCTAssertEqual(StubURLProtocol.methods, ["GET", "POST", "GET", "GET"])
        XCTAssertEqual(Array(StubURLProtocol.requestedPaths.prefix(2)), [messagePath, messagePath])
        XCTAssertEqual(reopened.events.map(\.seq), [1])
        XCTAssertTrue(reopened.pending.isEmpty)
    }

    func testUploadFailureSurvivesRelaunchAndDeleteIsLocal() async throws {
        for text in ["", "Hello"] {
            script(.init(500))
            let first = store()
            let send = try XCTUnwrap(first.send(text, files: [file]))
            XCTAssertEqual(first.pending.first?.status, .sending)
            XCTAssertFalse(first.isLoading)
            await send.value
            XCTAssertEqual(first.pending.first?.status, .failed)
            XCTAssertEqual(StubURLProtocol.requestedPaths, [path + "/files"])
            XCTAssertTrue(store("other").pending.isEmpty)
            XCTAssertTrue(store(project: "other").pending.isEmpty)
            let reopened = store()
            let item = try XCTUnwrap(reopened.pending.first)
            XCTAssertEqual(item.text, text)
            XCTAssertEqual(item.files, [file])
            reopened.delete(item)
            XCTAssertTrue(store().pending.isEmpty)
            XCTAssertEqual(StubURLProtocol.requestedPaths.count, 1)
        }
    }

    func testLostAcknowledgmentRequiresReceiptBeforeRetry() async throws {
        script(.init(0, error: .timedOut))
        let first = store()
        let send = try XCTUnwrap(first.send("Hello", files: [], id: id))
        await send.value
        let reopened = store()
        let item = try XCTUnwrap(reopened.pending.first)
        XCTAssertEqual(item.status, .unknown)
        script(.init(503))
        await reopened.retry(item)?.value
        XCTAssertEqual(StubURLProtocol.methods, ["GET"])
        XCTAssertEqual(reopened.pending.first?.status, .unknown)
        script(.init(200, #"{"accepted":true,"event":\#(event)}"#))
        await reopened.retry(item)?.value
        XCTAssertFalse(StubURLProtocol.methods.contains("POST"))
        XCTAssertTrue(reopened.pending.isEmpty)
        XCTAssertEqual(reopened.events.map(\.seq), [1])
        XCTAssertTrue(store().pending.isEmpty)
    }

    func testOwnerWorkAfterRelaunchDoesNotRetryReceivedMessage() async throws {
        script(.init(0, error: .timedOut))
        let original = store()
        await original.send("Hello", files: [], id: id)?.value
        XCTAssertEqual(original.pending.first?.status, .unknown)
        let action = #"{"seq":2,"type":"action","payload":{"action":"handoff","sourceSeq":1,"identifier":"ALP-1"}}"#
        for state in ["queued", "active", "waiting", "failed", "unknown"] {
            StubURLProtocol.script(stream: [], projects: .init(200), replies: [
                path: .init(200, "[\(event),\(action)]"),
                "/api/projects/p/bot": .init(200, #"{"ownerWork":{"1":"\#(state)","2":"active"}}"#)
            ])
            let reopened = store()
            await reopened.load()
            XCTAssertTrue(reopened.pending.isEmpty)
            XCTAssertNil(reopened.ownerWork(for: try XCTUnwrap(reopened.events.first)))
            let handoff = try XCTUnwrap(reopened.events.last)
            XCTAssertEqual(reopened.ownerWork(for: handoff)?.rawValue, state == "unknown" ? nil : state)
            XCTAssertFalse(StubURLProtocol.methods.contains("POST"))
        }
    }

    func testOwnerWorkSeparatesPartsOfOneReceipt() async throws {
        let actions = """
        [{"seq":2,"type":"action","payload":{"action":"handoff","sourceSeq":1,"part":1}},
         {"seq":3,"type":"action","payload":{"action":"handoff","sourceSeq":1,"part":2}}]
        """
        StubURLProtocol.script(stream: [], projects: .init(200), replies: [
            path: .init(200, actions),
            "/api/projects/p/bot": .init(200, #"{"ownerWork":{"1":"waiting","1:2":"active"}}"#)
        ])
        let channel = store()
        await channel.load()
        XCTAssertEqual(channel.events.map { channel.ownerWork(for: $0) }, [.waiting, .active])
    }

    func testSuccessAndRefreshKeepOneMessageEvenWhenBotFails() async throws {
        script(.init(200, #"{"accepted":true,"event":\#(event)}"#))
        let channel = store()
        let send = try XCTUnwrap(channel.send("Hello", files: [], id: id))
        XCTAssertEqual(channel.pending.first?.text, "Hello")
        await send.value
        await channel.load()
        XCTAssertEqual(channel.events.map(\.seq), [1])
        XCTAssertTrue(channel.pending.isEmpty)
        XCTAssertEqual(StubURLProtocol.methods.filter { $0 == "POST" }.count, 1)
    }

    func testFailedPartSurvivesUntilRetry() async throws {
        let channel = store()
        for (state, key, status) in [("failed", "", "Owner unavailable"), ("handed_off", "ENG-2", "Draft with owner")] {
            let body = """
            [{"seq":7,"type":"message","payload":{"text":"Use CSV. Fix search.","userId":"u"},"parts":[
              {"part":1,"sourceText":"Use CSV.","identifier":"ENG-1","handling":"forwarded","candidates":[]},
              {"part":2,"sourceText":"Fix search.","identifier":"\(key)","handling":"\(state)","candidates":[]}]}]
            """
            StubURLProtocol.script(stream: [], projects: .init(200), replies: [
                path: .init(200, body), "/api/projects/p/bot": .init(200, "{}")
            ])
            await channel.load()
            let event = try XCTUnwrap(channel.events.first)
            XCTAssertEqual(event.parts.map(\.identifier), ["ENG-1", key])
            XCTAssertEqual(event.parts.last?.status, status)
        }
    }

    func testChoiceReloadsBoundPartsAfterLostResponse() async throws {
        let recent = (100...599).map { #"{"seq":\#($0),"type":"notice"}"# }.joined(separator: ",")
        let pending = """
        [{"seq":7,"type":"message","payload":{"text":"Use CSV. Yes.","userId":"u"},"parts":[
          {"part":1,"sourceText":"Use CSV.","identifier":"ENG-1","handling":"forwarded","candidates":[]},
          {"part":2,"sourceText":"Yes.","identifier":"","handling":"pending","candidates":[
            {"id":"a","identifier":"ENG-2","title":"Export"}]}]},\(recent)]
        """
        let resolved = pending.replacingOccurrences(of: #""identifier":"","handling":"pending""#,
                                                    with: #""identifier":"ENG-2","handling":"forwarded""#)
        func respond(_ channel: String) {
            StubURLProtocol.script(stream: [], projects: .init(200), replies: [
                path: .init(200, channel), path + "/routes": .init(0, error: .timedOut),
                "/api/projects/p/bot": .init(200, "{}")
            ])
        }
        respond(pending)
        let channel = store()
        await channel.load()
        let message = try XCTUnwrap(channel.events.first)
        XCTAssertEqual(channel.events.count, 501)
        XCTAssertEqual(message.seq, 7)
        XCTAssertEqual(message.parts.map(\.part), [1, 2])
        XCTAssertEqual(message.parts.last?.candidates.first?.id, "a")
        respond(resolved)
        await channel.choose(seq: 7, part: 2, target: "a")
        XCTAssertEqual(StubURLProtocol.requestedPaths.filter { $0 == path + "/routes" }.count, 1)
        XCTAssertEqual(channel.events.first?.parts.map(\.identifier), ["ENG-1", "ENG-2"])
        XCTAssertFalse(channel.isDeciding)
    }

    func testOfflineEditAndRetryKeepTheAttachment() async throws {
        let first = store()
        StubURLProtocol.script(stream: [], projects: .init(200), replies: [
            path + "/files": .init(200, #"{"id":"file"}"#),
            path + "/messages/" + id.uuidString: .init(0, error: .notConnectedToInternet)
        ])
        await first.send("", files: [file], id: id)?.value
        XCTAssertEqual(first.pending.first?.status, .failed)
        let reopened = store()
        var edited = try XCTUnwrap(reopened.pending.first)
        edited.text = "Hello"
        XCTAssertEqual(reopened.pending.first?.text, "")
        script(.init(200, #"{"accepted":true,"event":\#(event)}"#))
        await reopened.retry(edited)?.value
        XCTAssertEqual(StubURLProtocol.requestedPaths.first, path + "/messages/" + id.uuidString)
        XCTAssertFalse(StubURLProtocol.requestedPaths.contains(path + "/files"))
        XCTAssertTrue(reopened.pending.isEmpty)
    }

    func testLateChannelEventOnlyReconcilesTheMatchingMessage() async throws {
        script(.init(504))
        let channel = store()
        await channel.send("Hello", files: [], id: id)?.value
        let other = UUID()
        await channel.send("Hello", files: [], id: other)?.value
        XCTAssertEqual(channel.pending.count, 2)
        await channel.load()
        XCTAssertEqual(channel.events.map(\.seq), [1])
        XCTAssertEqual(channel.pending.map(\.id), [other])
        XCTAssertEqual(store().pending.map(\.id), [other])
        XCTAssertEqual(StubURLProtocol.methods.filter { $0 == "POST" }.count, 2)
    }

    func testNegativeReceiptPermitsOnePostWithTheOriginalId() async throws {
        script(.init(504))
        let channel = store()
        await channel.send("Hello", files: [], id: id)?.value
        let item = try XCTUnwrap(channel.pending.first)
        let receipt = #"{"accepted":true,"event":\#(event)}"#
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            request.httpMethod == "GET" ? .init(200, #"{"accepted":false}"#) : .init(200, receipt)
        }
        let attempt = try XCTUnwrap(channel.retry(item))
        XCTAssertNil(channel.retry(item))
        await attempt.value
        XCTAssertEqual(Array(StubURLProtocol.methods.prefix(2)), ["GET", "POST"])
        XCTAssertEqual(Array(StubURLProtocol.requestedPaths.prefix(2)), Array(repeating: path + "/messages/" + id.uuidString, count: 2))
        XCTAssertTrue(channel.pending.isEmpty)
        XCTAssertEqual(channel.events.map(\.seq), [1])
    }

    func testSessionChangeDuringReceiptStopsRetry() async throws {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        await api.setTeam("team")
        let channel = ChannelStore(projectId: "p", userId: "u", api: api, root: root)
        script(.init(504))
        await channel.send("Hello", files: [], id: id)?.value
        let item = try XCTUnwrap(channel.pending.first)
        let started = expectation(description: "Receipt requested")
        let resume = DispatchSemaphore(value: 0)
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            guard request.httpMethod == "GET" else { return .init(500) }
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer first")
            started.fulfill()
            XCTAssertEqual(resume.wait(timeout: .now() + 5), .success)
            return .init(200, #"{"accepted":false}"#)
        }
        let retry = try XCTUnwrap(channel.retry(item))
        await fulfillment(of: [started], timeout: 3)
        await api.setToken("second")
        resume.signal()
        await retry.value
        XCTAssertEqual(StubURLProtocol.methods, ["GET"])
        XCTAssertEqual(store().pending.first?.status, .unknown)
        XCTAssertEqual(store().pending.first?.text, "Hello")
    }

    func testSwitchingTeamsDuringUploadStopsRemainingRequests() async throws {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        await api.setTeam("team")
        let channel = ChannelStore(projectId: "p", userId: "u", api: api, root: root)
        let started = expectation(description: "First upload")
        let resume = DispatchSemaphore(value: 0)
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "X-Cotask-Team"), "team")
            started.fulfill()
            XCTAssertEqual(resume.wait(timeout: .now() + 5), .success)
            return .init(200, #"{"id":"file"}"#)
        }
        let second = PickedFile(data: Data([3]), name: "second.txt", contentType: "text/plain")
        let send = try XCTUnwrap(channel.send("Hello", files: [file, second]))
        await fulfillment(of: [started], timeout: 3)
        await api.setTeam("other")
        await api.setTeam("team")
        resume.signal()
        await send.value
        XCTAssertEqual(StubURLProtocol.requestedPaths, [path + "/files"])
        XCTAssertEqual(store().pending.first?.files, [file, second])
        XCTAssertEqual(store().pending.first?.status, .failed)
    }

    func testUnreadableRecordDoesNotHideOtherMessages() async throws {
        script(.init(503))
        await store().send("Keep this", files: [file], id: id)?.value
        let directory = root.appending(path: "ChannelOutbox/u/p")
        let damaged = directory.appending(path: UUID().uuidString)
        let bytes = Data("Incomplete message".utf8)
        try bytes.write(to: damaged)
        let reopened = store()
        XCTAssertNotNil(reopened.errorMessage)
        XCTAssertFalse(reopened.isLoading)
        XCTAssertEqual(reopened.pending.map(\.id), [id])
        let intact = try XCTUnwrap(reopened.pending.first)
        XCTAssertEqual(intact.files, [file])
        XCTAssertEqual(intact.text, "Keep this")
        reopened.delete(intact)
        XCTAssertEqual(try Data(contentsOf: damaged), bytes)
        XCTAssertFalse(FileManager.default.fileExists(atPath: directory.appending(path: id.uuidString).path))
        XCTAssertEqual(StubURLProtocol.requestedPaths, [path + "/files"])
    }
}

@MainActor
final class ChannelRefreshTests: XCTestCase {
    private func refreshReturning401(_ api: APIClient, whileSuspended: () async -> Void) async -> ChannelStore {
        await api.setToken("first")
        let root = URL.temporaryDirectory.appending(path: UUID().uuidString)
        let channel = ChannelStore(projectId: "p", userId: "u", api: api, root: root)
        let started = expectation(description: "Channel events requested")
        let resume = DispatchGroup()
        resume.enter()
        StubURLProtocol.script(stream: [], projects: .init(200), replies: [
            "/api/projects/p/bot": .init(200, #"{"agentId":"a","status":"error"}"#)
        ]) { request in
            guard request.url?.path == "/api/projects/p/channel" else { return nil }
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer first")
            started.fulfill()
            return .init(401, gate: resume)
        }

        let refresh = _Concurrency.Task { await channel.load() }
        await fulfillment(of: [started], timeout: 3)
        await whileSuspended()
        resume.leave()
        await refresh.value
        return channel
    }

    func testEarlierLogin401KeepsNewLogin() async throws {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        let channel = await refreshReturning401(api) { await api.setToken("second") }

        XCTAssertFalse(channel.sessionExpired)
        XCTAssertNil(channel.errorMessage)
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer second")
            return .init(200, "[]")
        }
        _ = try await api.channelEvents(projectId: "p")
    }

    func testCurrentLogin401ExpiresSession() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        let channel = await refreshReturning401(api) {}

        XCTAssertTrue(channel.sessionExpired)
        let hasToken = await api.hasToken
        XCTAssertFalse(hasToken)
    }

    func testCurrentLoginExpiresWhenEventsReturn401BeforeBot() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        let root = URL.temporaryDirectory.appending(path: UUID().uuidString)
        let channel = ChannelStore(projectId: "p", userId: "u", api: api, root: root)
        let started = expectation(description: "Both reads started")
        started.expectedFulfillmentCount = 2
        let events = DispatchGroup()
        let bot = DispatchGroup()
        events.enter()
        bot.enter()
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer first")
            started.fulfill()
            return .init(401, gate: request.url?.lastPathComponent == "channel" ? events : bot)
        }

        let refresh = _Concurrency.Task { await channel.load() }
        await fulfillment(of: [started], timeout: 3)
        events.leave()
        // Wait for the API actor to process the first 401 before the second arrives.
        let deadline = ContinuousClock.now + .seconds(3)
        while await api.hasToken, ContinuousClock.now < deadline {
            await _Concurrency.Task.yield()
        }
        let hasToken = await api.hasToken
        XCTAssertFalse(hasToken)
        bot.leave()
        await refresh.value
        XCTAssertTrue(channel.sessionExpired)
    }

    func testTeamChangeKeeps401ForCurrentLogin() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        let channel = await refreshReturning401(api) { await api.setTeam("other") }

        XCTAssertTrue(channel.sessionExpired)
        let hasToken = await api.hasToken
        XCTAssertFalse(hasToken)
    }
}
