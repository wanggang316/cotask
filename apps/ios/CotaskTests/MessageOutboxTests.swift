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
}
