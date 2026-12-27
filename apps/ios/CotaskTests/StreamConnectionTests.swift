import XCTest
@testable import Cotask

/// The rules of ADR 0017 for one stream: pauses, resync, expiry, idle
/// connections and wakes.
@MainActor
final class StreamConnectionTests: XCTestCase {
    private let streamPath = "/api/projects/stream"

    private var pauses: [Duration] = []
    private var resyncs = 0
    private var events: [String] = []

    private func makeAPI() async -> APIClient {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("token")
        return api
    }

    private func connection(
        _ api: APIClient,
        policy: StreamPolicy = StreamPolicy(jitter: { $0 }),
        resyncOnFirstOpen: Bool = false,
        wakes: NotificationCenter = NotificationCenter()
    ) -> StreamConnection {
        pauses = []
        resyncs = 0
        events = []
        return StreamConnection(
            api: api,
            request: { try await api.projectsStreamRequest() },
            policy: policy,
            resyncOnFirstOpen: resyncOnFirstOpen,
            sleep: { [unowned self] in self.pauses.append($0) },
            wakes: wakes,
            resync: { [unowned self] in self.resyncs += 1 },
            onEvent: { [unowned self] event, data in self.events.append("\(event) \(data)") }
        )
    }

    func testTheDefaultJitterStaysWithinTwentyPercent() {
        let policy = StreamPolicy()
        for _ in 0..<200 {
            let pause = policy.jitter(.seconds(10))
            XCTAssertGreaterThanOrEqual(pause, .seconds(8))
            XCTAssertLessThanOrEqual(pause, .seconds(12))
        }
    }

    func testEveryReopenButTheFirstReadsTheSnapshot() async {
        let event = "event: changed\ndata: {}\n\n"
        StubURLProtocol.script(stream: [.init(200, event), .init(200, event), .init(404)], projects: .init(200))
        let api = await makeAPI()

        let end = await connection(api).run()

        XCTAssertEqual(end, .rejected(404))
        // The second open and the final client error read the snapshot.
        XCTAssertEqual(resyncs, 2)
        XCTAssertEqual(events, ["changed {}", "changed {}"])
        XCTAssertEqual(pauses, [1, 2].map { Duration.seconds($0) })
    }

    func testTheFirstOpenReadsTheSnapshotWhenAsked() async {
        StubURLProtocol.script(stream: [.init(200), .init(404)], projects: .init(200))
        let api = await makeAPI()

        _ = await connection(api, resyncOnFirstOpen: true).run()

        XCTAssertEqual(resyncs, 2)
    }

    func testUnauthorizedReportsTheExpiryOfTheLoginAndStops() async {
        StubURLProtocol.script(stream: [.init(401), .init(200)], projects: .init(200))
        let api = await makeAPI()

        let end = await connection(api).run()

        XCTAssertEqual(end, .expired)
        XCTAssertTrue(api.loginExpired)
        XCTAssertEqual(StubURLProtocol.requestedPaths.filter { $0 == streamPath }.count, 1)
        XCTAssertEqual(pauses, [])
    }

    func testUnauthorizedOfAnEarlierLoginDoesNotExpireTheNewOne() async {
        StubURLProtocol.script(stream: [.init(401, delay: 0.3)], projects: .init(200))
        let api = await makeAPI()
        let stream = connection(api)

        let run = _Concurrency.Task { await stream.run() }
        try? await _Concurrency.Task.sleep(for: .milliseconds(100))
        await api.setToken("second")
        _ = await run.value

        XCTAssertFalse(api.loginExpired)
        let hasToken = await api.hasToken
        XCTAssertTrue(hasToken)
    }

    func testAServerErrorPausesAndDoublesUpToTheCap() async {
        let failures = Array(repeating: StubURLProtocol.Reply(503), count: 7)
        StubURLProtocol.script(stream: failures + [.init(403)], projects: .init(200))
        let api = await makeAPI()

        let end = await connection(api).run()

        XCTAssertEqual(end, .rejected(403))
        XCTAssertEqual(pauses, [1, 2, 4, 8, 16, 30, 30].map { Duration.seconds($0) })
    }

    func testAnIdleConnectionIsClosedAndOpenedAgain() async {
        StubURLProtocol.script(stream: [.init(200, ":keepalive\n\n", hold: true), .init(404)], projects: .init(200))
        let api = await makeAPI()
        let policy = StreamPolicy(idleTimeout: .milliseconds(300), jitter: { $0 })

        let end = await connection(api, policy: policy).run()

        XCTAssertEqual(end, .rejected(404))
        XCTAssertEqual(pauses, [.seconds(1)])
        XCTAssertEqual(StubURLProtocol.requestedPaths.filter { $0 == streamPath }.count, 2)
    }

    func testAWakeReconnectsAtOnceWithoutAPause() async {
        StubURLProtocol.script(stream: [.init(200, hold: true), .init(404)], projects: .init(200))
        let api = await makeAPI()
        let wakes = NotificationCenter()
        let stream = connection(api, wakes: wakes)

        let run = _Concurrency.Task { await stream.run() }
        try? await _Concurrency.Task.sleep(for: .milliseconds(300))
        wakes.post(name: .cotaskStreamWake, object: nil)
        let end = await run.value

        XCTAssertEqual(end, .rejected(404))
        XCTAssertEqual(pauses, [])
        XCTAssertEqual(StubURLProtocol.requestedPaths.filter { $0 == streamPath }.count, 2)
    }

    func testCancellingTheTaskEndsAnOpenStream() async {
        StubURLProtocol.script(stream: [.init(200, hold: true)], projects: .init(200))
        let api = await makeAPI()
        let stream = connection(api)

        let run = _Concurrency.Task { await stream.run() }
        try? await _Concurrency.Task.sleep(for: .milliseconds(200))
        run.cancel()
        let end = await run.value

        XCTAssertEqual(end, .cancelled)
        XCTAssertEqual(pauses, [])
    }
}
