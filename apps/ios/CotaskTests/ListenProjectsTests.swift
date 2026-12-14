import XCTest
@testable import Cotask

@MainActor
final class ListenProjectsTests: XCTestCase {
    private let projectsJSON = """
    [{"id":"p1","key":"ENG","name":"Engineering","description":"","color":"","icon":"","status":"active",
      "taskCounter":0,"position":0,"createdAt":"","updatedAt":"","botStatus":"idle"}]
    """

    private let streamPath = "/api/projects/stream"
    private let listPath = "/api/projects"

    /// The pauses that the store asked for, in order.
    private var pauses: [Duration] = []

    private func makeStore() -> TaskStore {
        pauses = []
        let session = StubURLProtocol.session()
        let api = APIClient(baseURL: "https://cotask.test/api", session: session)
        return TaskStore(api: api, sleep: { [unowned self] in self.pauses.append($0) })
    }

    func testAClientErrorReadsTheListOnceAndStops() async {
        StubURLProtocol.script(stream: [.init(404)], projects: .init(200, projectsJSON))
        let store = makeStore()

        await store.listenProjects()

        XCTAssertEqual(StubURLProtocol.requestedPaths, [streamPath, listPath])
        XCTAssertEqual(store.projects.map(\.id), ["p1"])
        XCTAssertEqual(pauses, [])
        XCTAssertFalse(store.sessionExpired)
    }

    func testAClientErrorStopsEvenWhenTheListReadFails() async {
        StubURLProtocol.script(stream: [.init(403)], projects: .init(503))
        let store = makeStore()

        await store.listenProjects()

        XCTAssertEqual(StubURLProtocol.requestedPaths, [streamPath, listPath])
        XCTAssertNotNil(store.errorMessage)
        XCTAssertTrue(pauses.isEmpty)
    }

    func testAnExpiredSessionStopsAndStaysExpired() async {
        StubURLProtocol.script(stream: [.init(401)], projects: .init(200, projectsJSON))
        let store = makeStore()

        await store.listenProjects()

        XCTAssertTrue(store.sessionExpired)
        XCTAssertEqual(StubURLProtocol.requestedPaths, [streamPath, listPath])
        XCTAssertEqual(pauses, [])
    }

    func testAServerErrorRetriesWithAPauseThatDoublesUpToTheCap() async {
        let failures = Array(repeating: StubURLProtocol.Reply(503), count: 7)
        StubURLProtocol.script(stream: failures + [.init(404)], projects: .init(200, projectsJSON))
        let store = makeStore()

        await store.listenProjects()

        XCTAssertEqual(pauses, [1, 2, 4, 8, 16, 30, 30].map { Duration.seconds($0) })
        XCTAssertEqual(StubURLProtocol.requestedPaths.filter { $0 == streamPath }.count, 8)
        // The list is read once while there is no stream, and once at the
        // final client error.
        XCTAssertEqual(StubURLProtocol.requestedPaths.filter { $0 == listPath }.count, 2)
        XCTAssertEqual(store.projects.map(\.id), ["p1"])
        XCTAssertFalse(store.sessionExpired)
    }

    func testAnOpenStreamStartsThePausesAgain() async {
        let event = "event: bot_status\ndata: {\"projectId\":\"p1\",\"botStatus\":\"working\"}\n\n"
        StubURLProtocol.script(
            stream: [.init(503), .init(503), .init(200, event), .init(503), .init(404)],
            projects: .init(200, projectsJSON)
        )
        let store = makeStore()

        await store.listenProjects()

        XCTAssertEqual(pauses, [1, 2, 1, 2].map { Duration.seconds($0) })
    }
}

@MainActor
final class TaskStoreLoginTests: XCTestCase {
    private let file = PickedFile(data: Data([1]), name: "private.txt", contentType: "text/plain")

    private func checkEarlierLogin401(path: String, operation: @escaping @MainActor (TaskStore) async -> Void) async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        let store = TaskStore(api: api)
        let started = expectation(description: "Request sent under the first login")
        let gate = DispatchGroup()
        gate.enter()
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            XCTAssertEqual(request.url?.path, path)
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer first")
            started.fulfill()
            return .init(401, gate: gate)
        }

        let pending = _Concurrency.Task { await operation(store) }
        await fulfillment(of: [started], timeout: 3)
        await api.setToken(nil)
        store.reset()
        await api.setToken("second")
        store.errorMessage = "Second login error"
        gate.leave()
        await pending.value

        XCTAssertEqual(store.errorMessage, "Second login error")
        XCTAssertFalse(store.sessionExpired)
        let hasToken = await api.hasToken
        XCTAssertTrue(hasToken)
    }

    func testEarlierUpload401PreservesNewLoginBanner() async {
        await checkEarlierLogin401(path: "/api/tasks/t/attachments") { [file] store in
            let result = await store.uploadFiles(taskId: "t", files: [file]) { _ in
                XCTFail("A rejected file must not count as uploaded")
            }
            XCTAssertEqual(result, .cancelled)
        }
    }

    func testEarlierRead401PreservesNewLoginBanner() async {
        await checkEarlierLogin401(path: "/api/tasks") { store in
            await store.refreshTasks()
        }
    }

    func testCurrentUpload401ExpiresLogin() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        let store = TaskStore(api: api)
        StubURLProtocol.script(stream: [], projects: .init(200)) { _ in .init(401) }

        let result = await store.uploadFiles(taskId: "t", files: [file]) { _ in XCTFail("Upload rejected") }

        XCTAssertEqual(result, .unauthorized)
        XCTAssertTrue(store.sessionExpired)
        XCTAssertNil(store.errorMessage)
        let hasToken = await api.hasToken
        XCTAssertFalse(hasToken)
    }

    func testUploadFailureReturnsFileErrorForRetry() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        let store = TaskStore(api: api)
        StubURLProtocol.script(stream: [], projects: .init(200)) { _ in .init(413, #"{"error":"Too large"}"#) }

        let result = await store.uploadFiles(taskId: "t", files: [file]) { _ in XCTFail("Upload rejected") }

        XCTAssertEqual(result, .failed("private.txt failed to upload: Too large"))
        XCTAssertFalse(store.sessionExpired)
    }
}
