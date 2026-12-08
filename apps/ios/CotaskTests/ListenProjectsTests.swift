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
