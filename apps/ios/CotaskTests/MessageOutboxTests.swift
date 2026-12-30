import XCTest
@testable import Cotask

/// ADR 0017: room and chat messages go through an outbox with a client id.
@MainActor
final class MessageOutboxTests: XCTestCase {
    private var root: URL!
    private let id = UUID(uuidString: "6F9619FF-8B86-D011-B42D-00C04FC964FF")!
    private var path: String { "/api/tasks/t/room/messages/\(id.uuidString.lowercased())" }
    private var accepted = 0

    override func setUp() async throws {
        root = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        accepted = 0
    }

    override func tearDown() async throws {
        try? FileManager.default.removeItem(at: root)
    }

    private func event(_ clientId: String) -> String {
        """
        {"accepted":true,"event":{"taskId":"t","seq":3,"type":"message","runId":null,\
        "payload":{"text":"Hi","userId":"u","clientId":"\(clientId)"},"createdAt":"2026-12-15T00:00:00Z"}}
        """
    }

    private func outbox(_ api: APIClient) -> MessageOutbox {
        let store = RoomStore(taskId: "t", api: api)
        store.openOutbox(userId: "u", root: root)
        return store.outbox!
    }

    private func makeAPI() async -> APIClient {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("token")
        return api
    }

    func testASentCommentLeavesTheOutbox() async throws {
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            request.httpMethod == "POST" && request.url?.path == self.path ? .init(200, self.event(self.id.uuidString.lowercased())) : nil
        }
        let box = outbox(await makeAPI())

        await box.send("Hi", id: id)?.value

        XCTAssertTrue(box.pending.isEmpty)
        XCTAssertTrue(StubURLProtocol.requestedPaths.contains(path))
    }

    func testAnUncertainCommentReadsTheReceiptBeforeItIsSentAgain() async throws {
        var posts = 0
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            guard request.url?.path == self.path else { return nil }
            if request.httpMethod == "POST" {
                posts += 1
                return .init(502)
            }
            return .init(200, self.event(self.id.uuidString.lowercased()))
        }
        let box = outbox(await makeAPI())

        await box.send("Hi", id: id)?.value
        XCTAssertEqual(box.pending.first?.status, .unknown)

        await box.retry(box.pending[0])?.value

        XCTAssertTrue(box.pending.isEmpty)
        XCTAssertEqual(posts, 1)
    }

    func testARefusedCommentFailsAndStaysAcrossLaunches() async throws {
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            request.url?.path == self.path ? .init(413, #"{"error":"too big"}"#) : nil
        }
        let api = await makeAPI()
        let box = outbox(api)

        await box.send("Hi", id: id)?.value
        XCTAssertEqual(box.pending.first?.status, .failed)

        let again = outbox(api)
        XCTAssertEqual(again.pending.map(\.id), [id])
        XCTAssertEqual(again.pending.first?.status, .failed)
    }

    func testAMessageThatWasSendingWhenTheAppStoppedIsUncertain() async throws {
        let item = PendingMessage(id: id, createdAt: Date(), text: "Hi", files: [], status: .sending)
        try await item.save(in: root.appending(path: "RoomOutbox").appending(component: "u").appending(component: "t"))

        let box = outbox(await makeAPI())

        XCTAssertEqual(box.pending.first?.status, .unknown)
    }

    func testTheRoomDropsCommentsThatItShows() async throws {
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            request.url?.path == self.path ? .init(500) : nil
        }
        let box = outbox(await makeAPI())
        await box.send("Hi", id: id)?.value
        XCTAssertEqual(box.pending.count, 1)

        box.reconcile(sentIDs: [id.uuidString.uppercased()])

        XCTAssertTrue(box.pending.isEmpty)
    }

    func testOnlySurelyRefusedErrorsMarkAMessageFailed() {
        XCTAssertTrue(MessageOutbox.surelyNotSent(.server(409, "")))
        XCTAssertTrue(MessageOutbox.surelyNotSent(.offline("")))
        XCTAssertFalse(MessageOutbox.surelyNotSent(.server(502, "")))
        XCTAssertFalse(MessageOutbox.surelyNotSent(.network("")))
    }

    private func requestBody(_ request: URLRequest) -> Data {
        if let body = request.httpBody { return body }
        guard let stream = request.httpBodyStream else { return Data() }
        stream.open()
        defer { stream.close() }
        var data = Data()
        var buffer = [UInt8](repeating: 0, count: 1024)
        while stream.hasBytesAvailable {
            let count = stream.read(&buffer, maxLength: buffer.count)
            if count <= 0 { break }
            data.append(buffer, count: count)
        }
        return data
    }

    private var stubTaskJSON: String {
        #"{"id":"t","number":1,"identifier":"ENG-1","title":"CSV export","description":"","status":"in_progress","priority":2,"projectId":null,"stateId":null,"state":"In Progress","assigneeId":null,"parentId":null,"dueDate":null,"estimate":null,"labels":[],"roomStatus":"needs_input","roomDetail":"implementer waits for your answer","version":1,"createdAt":"2026-12-15T00:00:00Z","updatedAt":"2026-12-15T00:00:00Z"}"#
    }

    private var stubRoomJSON: String {
        #"{"taskId":"t","status":"working","detail":"implementer is working","parked":"","run":null,"roles":[],"owner":null,"pendingWorkerQuestions":[],"workspace":null,"lastSeq":4}"#
    }

    func testPostQuickReplyUsesActiveSessionIDAndKeepsErrorNil() async throws {
        var capturedPath: String?
        var capturedBody: [String: String]?
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            let reqPath = request.url?.path ?? ""
            if request.httpMethod == "POST", reqPath.hasPrefix("/api/tasks/t/room/messages/") {
                capturedPath = reqPath
                let clientId = String(reqPath.split(separator: "/").last ?? "")
                capturedBody = try? JSONDecoder().decode([String: String].self, from: self.requestBody(request))
                return .init(200, self.event(clientId))
            }
            switch reqPath {
            case "/api/tasks/t":
                return .init(200, self.stubTaskJSON)
            case "/api/tasks/t/room":
                return .init(200, self.stubRoomJSON)
            case "/api/tasks/t/room/events", "/api/tasks/t/attachments":
                return .init(200, "[]")
            default:
                return nil
            }
        }
        let api = await makeAPI()
        let store = RoomStore(taskId: "t", api: api)

        await store.postQuickReply("Use CSV")

        XCTAssertNotNil(capturedPath)
        XCTAssertEqual(capturedBody?["text"], "Use CSV")
        XCTAssertNil(store.errorMessage)
        XCTAssertFalse(store.sessionExpired)
    }

    func testRoomStoreRunSuppressesCancellationError() async throws {
        let gate = DispatchGroup()
        gate.enter()
        let started = expectation(description: "quick reply request started")
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            let reqPath = request.url?.path ?? ""
            if request.httpMethod == "POST", reqPath.hasPrefix("/api/tasks/t/room/messages/") {
                let clientId = String(reqPath.split(separator: "/").last ?? "")
                started.fulfill()
                return .init(200, self.event(clientId), gate: gate)
            }
            switch reqPath {
            case "/api/tasks/t":
                return .init(200, self.stubTaskJSON)
            case "/api/tasks/t/room":
                return .init(200, self.stubRoomJSON)
            case "/api/tasks/t/room/events", "/api/tasks/t/attachments":
                return .init(200, "[]")
            default:
                return nil
            }
        }
        let api = await makeAPI()
        let store = RoomStore(taskId: "t", api: api)

        let task = _Concurrency.Task {
            await store.postQuickReply("Use CSV")
        }
        await fulfillment(of: [started], timeout: 5)
        // Changing team invalidates the captured sessionID so perform throws CancellationError.
        await api.setTeam("team-other")
        gate.leave()
        await task.value

        XCTAssertNil(store.errorMessage)
        XCTAssertFalse(store.sessionExpired)
    }

    func testRoomDecodesPendingWorkerQuestionsAndReplyWorkerSubmitsQuestionID() async throws {
        let json = """
        {
          "taskId": "t",
          "status": "needs_input",
          "detail": "implementer waits for your answer",
          "parked": "",
          "run": null,
          "roles": [],
          "owner": null,
          "pendingWorkerQuestions": [
            {
              "id": "wq-work-a1",
              "role": "implementer",
              "stepId": "work",
              "question": "Should empty cells be quoted?",
              "askedAt": "2026-12-30T00:00:00Z"
            }
          ],
          "workspace": null,
          "lastSeq": 5
        }
        """
        let decoded = try JSONDecoder().decode(Room.self, from: Data(json.utf8))
        XCTAssertEqual(decoded.pendingWorkerQuestions.count, 1)
        XCTAssertEqual(decoded.pendingWorkerQuestions[0].id, "wq-work-a1")
        XCTAssertEqual(decoded.pendingWorkerQuestions[0].role, "implementer")
        XCTAssertEqual(decoded.pendingWorkerQuestions[0].stepId, "work")
        XCTAssertEqual(decoded.pendingWorkerQuestions[0].question, "Should empty cells be quoted?")
        XCTAssertEqual(decoded.pendingWorkerQuestions[0].askedAt, "2026-12-30T00:00:00Z")

        let emptyRoom = try JSONDecoder().decode(Room.self, from: Data(stubRoomJSON.utf8))
        XCTAssertTrue(emptyRoom.pendingWorkerQuestions.isEmpty)

        var capturedBody: [String: String]?
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            let reqPath = request.url?.path ?? ""
            if request.httpMethod == "POST", reqPath == "/api/tasks/t/room/reply-worker" {
                capturedBody = try? JSONDecoder().decode([String: String].self, from: self.requestBody(request))
                return .init(200, #"{"status":"replied"}"#)
            }
            switch reqPath {
            case "/api/tasks/t":
                return .init(200, self.stubTaskJSON)
            case "/api/tasks/t/room":
                return .init(200, self.stubRoomJSON)
            case "/api/tasks/t/room/events", "/api/tasks/t/attachments":
                return .init(200, "[]")
            default:
                return nil
            }
        }
        let api = await makeAPI()
        let store = RoomStore(taskId: "t", api: api)

        let ok = await store.replyWorker(questionId: "wq-work-a1", answer: "Leave empty cells unquoted.")

        XCTAssertTrue(ok)
        XCTAssertEqual(capturedBody?["questionId"], "wq-work-a1")
        XCTAssertEqual(capturedBody?["answer"], "Leave empty cells unquoted.")
        XCTAssertNil(store.errorMessage)
        XCTAssertFalse(store.sessionExpired)
    }
}
