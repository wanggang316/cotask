import Observation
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

    private func makeStore(stableAfter: Duration = .seconds(10)) -> TaskStore {
        pauses = []
        let session = StubURLProtocol.session()
        let api = APIClient(baseURL: "https://cotask.test/api", session: session)
        let policy = StreamPolicy(stableAfter: stableAfter, jitter: { $0 })
        return TaskStore(api: api, streamPolicy: policy, sleep: { [unowned self] in self.pauses.append($0) })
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

    func testAStableStreamStartsThePausesAgain() async {
        let event = "event: bot_status\ndata: {\"projectId\":\"p1\",\"botStatus\":\"working\"}\n\n"
        StubURLProtocol.script(
            stream: [.init(503), .init(503), .init(200, event), .init(503), .init(404)],
            projects: .init(200, projectsJSON)
        )
        let store = makeStore(stableAfter: .zero)

        await store.listenProjects()

        XCTAssertEqual(pauses, [1, 2, 1, 2].map { Duration.seconds($0) })
    }

    func testAStreamThatClosesAtOnceKeepsThePausesGrowing() async {
        StubURLProtocol.script(
            stream: [.init(503), .init(200), .init(503), .init(404)],
            projects: .init(200, projectsJSON)
        )
        let store = makeStore()

        await store.listenProjects()

        XCTAssertEqual(pauses, [1, 2, 4].map { Duration.seconds($0) })
    }
}

@MainActor
final class TaskStoreLoginTests: XCTestCase {
    private let file = PickedFile(data: Data([1]), name: "private.txt", contentType: "text/plain")

    private let request = TaskCreateRequest(
        title: "Issue", description: "", status: "backlog", priority: 0, projectId: "p", labelIds: []
    )

    private func scriptCreation(refresh: StubURLProtocol.Reply, started: XCTestExpectation? = nil) {
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            switch (request.httpMethod, request.url?.path) {
            case ("POST", "/api/tasks"):
                return .init(201, #"{"id":"t","number":1,"identifier":"P-1","title":"Issue"}"#)
            case ("GET", "/api/tasks"):
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer first")
                started?.fulfill()
                return refresh
            case ("POST", "/api/tasks/t/attachments"):
                XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer first")
                return .init(201, #"{"id":"attachment"}"#)
            default:
                XCTFail("Unexpected request")
                return .init(404)
            }
        }
    }

    func testStates401BeforeCreate401StillReportsExpiry() async {
        await checkStates401BeforeCreation(status: 401)
    }

    func testStates401BeforeCreate201ReportsExpiryWithoutFurtherRequests() async {
        await checkStates401BeforeCreation(status: 201)
    }

    private func checkStates401BeforeCreation(status: Int) async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        let store = TaskStore(api: api)
        let sessionID = api.sessionID
        let started = expectation(description: "Both requests started")
        started.expectedFulfillmentCount = 2
        let states = DispatchGroup()
        let create = DispatchGroup()
        states.enter()
        create.enter()
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer first")
            started.fulfill()
            switch (request.httpMethod, request.url?.path) {
            case ("GET", "/api/projects/p/states"): return .init(401, gate: states)
            case ("POST", "/api/tasks"):
                return .init(status, #"{"id":"t","number":1,"identifier":"P-1","title":"Issue"}"#, gate: create)
            default:
                XCTFail("Unexpected request")
                return .init(404)
            }
        }

        async let load: Void = store.loadStates(projectId: "p")
        async let issue = store.createTask(request, sessionID: sessionID)
        await fulfillment(of: [started], timeout: 3)
        states.leave()
        await load
        let hasToken = await api.hasToken
        XCTAssertFalse(hasToken)
        XCTAssertTrue(store.sessionExpired)
        // Consume the first signal so it cannot mask a lost second 401.
        if status == 401 { store.sessionExpired = false }
        create.leave()
        let created = await issue
        XCTAssertNil(created)
        XCTAssertTrue(store.sessionExpired)

        let retry = await store.uploadFiles(taskId: "t", files: [file], sessionID: sessionID) { _ in
            XCTFail("Expired retry must not upload")
        }
        XCTAssertEqual(retry, .cancelled)
        XCTAssertEqual(StubURLProtocol.methods.count, 2)
    }

    func testStates401BetweenUploadFailureAndRetryExpiresLogin() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        let store = TaskStore(api: api)
        let sessionID = api.sessionID
        let started = expectation(description: "States requested before upload")
        let states = DispatchGroup()
        states.enter()
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            switch (request.httpMethod, request.url?.path) {
            case ("GET", "/api/projects/p/states"):
                started.fulfill()
                return .init(401, gate: states)
            case ("POST", "/api/tasks/t/attachments"):
                return .init(413, #"{"error":"Too large"}"#)
            default:
                XCTFail("Unexpected request")
                return .init(404)
            }
        }
        async let load: Void = store.loadStates(projectId: "p")
        await fulfillment(of: [started], timeout: 3)
        let result = await store.uploadFiles(taskId: "t", files: [file], sessionID: sessionID) { _ in
            XCTFail("Upload rejected")
        }
        XCTAssertEqual(result, .failed("private.txt failed to upload: Too large"))
        XCTAssertFalse(store.sessionExpired)
        states.leave()
        await load
        XCTAssertTrue(store.sessionExpired)
        let hasToken = await api.hasToken
        XCTAssertFalse(hasToken)
        let retry = await store.uploadFiles(taskId: "t", files: [file], sessionID: sessionID) { _ in
            XCTFail("Expired retry must not upload")
        }
        XCTAssertEqual(retry, .cancelled)
        XCTAssertEqual(StubURLProtocol.methods, ["GET", "POST"])
    }

    func testDelayedUnauthorizedHandlerCannotSignOutReplacementLogin() async throws {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        let app = AppStore(api: api)
        let user = User(id: "u", email: "test@example.com", name: "Test", avatarUrl: nil, createdAt: "", updatedAt: "")
        await api.setToken("first")
        app.phase = .authenticated(user)
        let started = expectation(description: "Agents and runtimes requested")
        started.expectedFulfillmentCount = 2
        let agents = DispatchGroup()
        let runtimes = DispatchGroup()
        agents.enter()
        runtimes.enter()
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer first")
            started.fulfill()
            switch request.url?.path {
            case "/api/agents": return .init(200, "[]", gate: agents)
            case "/api/runtimes": return .init(401, gate: runtimes)
            default:
                XCTFail("Unexpected request")
                return .init(404)
            }
        }

        // Match AgentsView.load: the second error waits for the first result.
        async let list = api.agents(includeArchived: true)
        async let machines = api.runtimes()
        await fulfillment(of: [started], timeout: 3)
        runtimes.leave()
        let deadline = ContinuousClock.now + .seconds(3)
        while !app.sessionExpired, ContinuousClock.now < deadline { await _Concurrency.Task.yield() }
        XCTAssertTrue(app.sessionExpired)
        await app.handleUnauthorized()
        XCTAssertEqual(app.phase, .login)
        await api.setToken("second")
        app.phase = .authenticated(user)
        app.authError = nil
        app.data.errorMessage = "Second login error"
        agents.leave()
        _ = try await list
        do {
            _ = try await machines
            XCTFail("Expected the stored 401")
        } catch APIError.unauthorized {
            await app.handleUnauthorized()
        }
        XCTAssertEqual(app.phase, .authenticated(user))
        XCTAssertNil(app.authError)
        XCTAssertEqual(app.data.errorMessage, "Second login error")
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer second")
            return .init(200, "[]")
        }
        _ = try await api.agents()
    }

    func testDelayedStoreExpiryCannotSignOutReplacementLogin() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        let app = AppStore(api: api)
        let user = User(id: "u", email: "test@example.com", name: "Test", avatarUrl: nil, createdAt: "", updatedAt: "")
        await api.setToken("first")
        app.phase = .authenticated(user)
        let projects = DispatchGroup()
        projects.enter()
        StubURLProtocol.script(stream: [], projects: .init(200, "[]", gate: projects), replies: [
            "/api/tasks": .init(401)
        ])
        async let refresh: Void = app.data.refreshAll()
        let deadline = ContinuousClock.now + .seconds(3)
        while !app.sessionExpired, ContinuousClock.now < deadline { await _Concurrency.Task.yield() }
        XCTAssertTrue(app.sessionExpired)
        await app.handleUnauthorized()
        await api.setToken("second")
        app.phase = .authenticated(user)
        projects.leave()
        await refresh
        XCTAssertFalse(app.sessionExpired)
        XCTAssertFalse(app.data.sessionExpired)
        let hasToken = await api.hasToken
        XCTAssertTrue(hasToken)
    }

    func testProjectStreamExpiryStillReachesAuthGate() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        let app = AppStore(api: api)
        await api.setToken("first")
        app.phase = .authenticated(User(
            id: "u", email: "test@example.com", name: "Test", avatarUrl: nil, createdAt: "", updatedAt: ""
        ))
        StubURLProtocol.script(stream: [.init(401)], projects: .init(200, "[]"))
        await app.data.listenProjects()
        XCTAssertTrue(app.sessionExpired)
        await api.setTeam("other")
        await app.handleUnauthorized()
        XCTAssertEqual(app.phase, .login)
        let hasToken = await api.hasToken
        XCTAssertFalse(hasToken)
    }

    func testInbox401BetweenUploadFailureAndRetryExpiresLogin() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        let app = AppStore(api: api)
        app.phase = .authenticated(User(
            id: "u", email: "test@example.com", name: "Test", avatarUrl: nil, createdAt: "", updatedAt: ""
        ))
        let sessionID = api.sessionID
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer first")
            switch (request.httpMethod, request.url?.path) {
            case ("POST", "/api/tasks/t/attachments"): return .init(413, #"{"error":"Too large"}"#)
            case ("GET", "/api/notifications/count"): return .init(401)
            default:
                XCTFail("Unexpected request")
                return .init(404)
            }
        }
        let result = await app.data.uploadFiles(taskId: "t", files: [file], sessionID: sessionID) { _ in
            XCTFail("Upload rejected")
        }
        XCTAssertEqual(result, .failed("private.txt failed to upload: Too large"))
        let changed = expectation(description: "Auth gate notified")
        let expired = withObservationTracking {
            app.sessionExpired
        } onChange: {
            changed.fulfill()
        }
        XCTAssertFalse(expired)
        await app.inbox.refreshCount()
        await fulfillment(of: [changed], timeout: 3)
        let hasToken = await api.hasToken
        XCTAssertFalse(hasToken)
        XCTAssertTrue(app.sessionExpired)
        let retry = await app.data.uploadFiles(taskId: "t", files: [file], sessionID: sessionID) { _ in
            XCTFail("Expired retry must not upload")
        }
        XCTAssertEqual(retry, .cancelled)
        XCTAssertTrue(app.sessionExpired)
        XCTAssertEqual(StubURLProtocol.methods, ["POST", "GET"])
        await api.setToken("second")
        XCTAssertFalse(app.sessionExpired)
    }

    func testRejectedLoginDoesNotReportSessionExpiry() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        let app = AppStore(api: api)
        app.phase = .login
        StubURLProtocol.script(stream: [], projects: .init(200)) { _ in .init(401) }
        await app.login(email: "test@example.com", password: "invalid")
        XCTAssertEqual(app.phase, .login)
        XCTAssertNotNil(app.authError)
        XCTAssertFalse(api.loginExpired)
        XCTAssertFalse(app.sessionExpired)
    }

    func testEarlierStates401PreservesNewLoginBanner() async {
        await checkEarlierLogin401(path: "/api/projects/p/states") { store, _ in
            await store.loadStates(projectId: "p")
        }
    }

    func testNewSessionIDAfterExpiryDoesNotAuthorizeWrites() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        let store = TaskStore(api: api)
        StubURLProtocol.script(stream: [], projects: .init(200)) { _ in .init(401) }
        await store.loadStates(projectId: "p")
        let hasToken = await api.hasToken
        XCTAssertFalse(hasToken)

        let created = await store.createTask(request, sessionID: api.sessionID)
        let upload = await store.uploadFiles(taskId: "t", files: [file], sessionID: api.sessionID) { _ in
            XCTFail("Expired credentials must not upload")
        }
        XCTAssertNil(created)
        XCTAssertEqual(upload, .unauthorized)
        XCTAssertTrue(store.sessionExpired)
        XCTAssertEqual(StubURLProtocol.requestedPaths, ["/api/projects/p/states"])
    }

    func testLoginSwitchDuringCreationRefreshStopsUpload() async throws {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        await api.setTeam("team")
        let store = TaskStore(api: api)
        let started = expectation(description: "Created issue is being refreshed")
        let gate = DispatchGroup()
        gate.enter()
        scriptCreation(refresh: .init(401, gate: gate), started: started)

        let sessionID = api.sessionID
        let pending = _Concurrency.Task { [request, file] in
            guard let task = await store.createTask(request, sessionID: sessionID) else { return }
            XCTFail("The old issue must not be returned for upload")
            _ = await store.uploadFiles(taskId: task.id, files: [file], sessionID: sessionID) { _ in
                XCTFail("Unexpected upload")
            }
        }
        await fulfillment(of: [started], timeout: 3)
        await api.setToken("second")
        store.reset()
        store.errorMessage = "Second login error"
        gate.leave()
        await pending.value

        XCTAssertEqual(StubURLProtocol.methods, ["POST", "GET"])
        XCTAssertEqual(store.errorMessage, "Second login error")
        XCTAssertFalse(store.sessionExpired)
        XCTAssertTrue(store.tasks.isEmpty)
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer second")
            return .init(200, "[]")
        }
        _ = try await api.tasks(filter: TaskQuery())
    }

    func testCreationRefreshServerErrorStillAllowsUpload() async throws {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        let store = TaskStore(api: api)
        scriptCreation(refresh: .init(503))
        let sessionID = api.sessionID
        let created = await store.createTask(request, sessionID: sessionID)
        let task = try XCTUnwrap(created)
        let result = await store.uploadFiles(taskId: task.id, files: [file], sessionID: sessionID) { _ in }
        XCTAssertEqual(result, .uploaded)
        XCTAssertEqual(StubURLProtocol.methods, ["POST", "GET", "POST"])
    }

    func testCurrentCreationRefresh401ExpiresLoginAndStopsUpload() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        let store = TaskStore(api: api)
        scriptCreation(refresh: .init(401))
        let created = await store.createTask(request, sessionID: api.sessionID)
        XCTAssertNil(created)
        XCTAssertTrue(store.sessionExpired)
        let hasToken = await api.hasToken
        XCTAssertFalse(hasToken)
    }

    func testLoginSwitchDuringUploadStopsRemainingFilesAndRetry() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        let store = TaskStore(api: api)
        let started = expectation(description: "First file requested")
        let gate = DispatchGroup()
        gate.enter()
        StubURLProtocol.script(stream: [], projects: .init(200)) { request in
            XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer first")
            started.fulfill()
            return .init(201, #"{"id":"attachment"}"#, gate: gate)
        }
        let sessionID = api.sessionID
        let pending = _Concurrency.Task { [file] in
            await store.uploadFiles(taskId: "t", files: [file, file], sessionID: sessionID) { _ in
                XCTFail("A stale upload must not update the draft")
            }
        }
        await fulfillment(of: [started], timeout: 3)
        await api.setToken("second")
        store.reset()
        store.errorMessage = "Second login error"
        gate.leave()
        let result = await pending.value
        XCTAssertEqual(result, .cancelled)
        let retry = await store.uploadFiles(taskId: "t", files: [file], sessionID: sessionID) { _ in
            XCTFail("A stale retry must not upload")
        }
        XCTAssertEqual(retry, .cancelled)
        XCTAssertEqual(StubURLProtocol.methods, ["POST"])
        XCTAssertEqual(store.errorMessage, "Second login error")
        XCTAssertFalse(store.sessionExpired)
    }

    private func checkEarlierLogin401(
        path: String, operation: @escaping @MainActor (TaskStore, UUID) async -> Void
    ) async {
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

        let pending = _Concurrency.Task { await operation(store, api.sessionID) }
        await fulfillment(of: [started], timeout: 3)
        await api.setToken(nil)
        store.reset()
        await api.setToken("second")
        store.errorMessage = "Second login error"
        gate.leave()
        await pending.value

        XCTAssertEqual(store.errorMessage, "Second login error")
        XCTAssertFalse(store.sessionExpired)
        XCTAssertFalse(api.loginExpired)
        let hasToken = await api.hasToken
        XCTAssertTrue(hasToken)
    }

    func testEarlierUpload401PreservesNewLoginBanner() async {
        await checkEarlierLogin401(path: "/api/tasks/t/attachments") { [file] store, sessionID in
            let result = await store.uploadFiles(taskId: "t", files: [file], sessionID: sessionID) { _ in
                XCTFail("A rejected file must not count as uploaded")
            }
            XCTAssertEqual(result, .cancelled)
        }
    }

    func testEarlierRead401PreservesNewLoginBanner() async {
        await checkEarlierLogin401(path: "/api/tasks") { store, _ in
            await store.refreshTasks()
        }
    }

    func testCurrentUpload401ExpiresLogin() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        let store = TaskStore(api: api)
        StubURLProtocol.script(stream: [], projects: .init(200)) { _ in .init(401) }

        let result = await store.uploadFiles(taskId: "t", files: [file], sessionID: api.sessionID) { _ in
            XCTFail("Upload rejected")
        }

        XCTAssertEqual(result, .unauthorized)
        XCTAssertTrue(store.sessionExpired)
        XCTAssertNil(store.errorMessage)
        let hasToken = await api.hasToken
        XCTAssertFalse(hasToken)
    }

    func testUploadFailureReturnsFileErrorForRetry() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        await api.setToken("first")
        let store = TaskStore(api: api)
        StubURLProtocol.script(stream: [], projects: .init(200)) { _ in .init(413, #"{"error":"Too large"}"#) }

        let result = await store.uploadFiles(taskId: "t", files: [file], sessionID: api.sessionID) { _ in
            XCTFail("Upload rejected")
        }

        XCTAssertEqual(result, .failed("private.txt failed to upload: Too large"))
        XCTAssertFalse(store.sessionExpired)
    }
}
