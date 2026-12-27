import XCTest
@testable import Cotask

final class PushRouteTests: XCTestCase {
    func testReadsTheTeamAndTaskOfAPush() {
        let payload: [AnyHashable: Any] = [
            "aps": ["alert": ["title": "COT-1 · Title", "body": "Owner needs your input"]],
            "teamId": "team-1", "taskId": "task-1", "notificationId": "n-1",
        ]
        XCTAssertEqual(PushRoute(userInfo: payload), PushRoute(teamId: "team-1", taskId: "task-1"))
    }

    func testAPushWithoutATaskOpensNothing() {
        XCTAssertNil(PushRoute(userInfo: ["aps": [:], "teamId": "team-1"]))
        XCTAssertNil(PushRoute(userInfo: ["teamId": "", "taskId": "task-1"]))
        XCTAssertNil(PushRoute(userInfo: ["teamId": 1, "taskId": 2]))
    }

    /// A push of the selected team asks the inbox to open its task.
    @MainActor
    func testOpeningAPushOfTheSelectedTeamRequestsItsTask() async {
        let api = APIClient(baseURL: "https://cotask.test/api", session: StubURLProtocol.session(), tokenStore: nil)
        let store = AppStore(api: api)
        let team = Team(id: "team-1", name: "T", slug: "t", createdAt: "", updatedAt: "", role: nil)
        store.teams = [team]
        store.teamPhase = .selected(team)
        await store.open(PushRoute(teamId: "team-1", taskId: "task-9"))
        XCTAssertEqual(store.inbox.requestedTaskId, "task-9")
        store.inbox.reset()
        XCTAssertNil(store.inbox.requestedTaskId)
    }
}
