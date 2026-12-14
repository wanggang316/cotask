import XCTest
@testable import Cotask

final class AgentPresentationTests: XCTestCase {
    private func agent(_ id: String, device: String, online: Bool, name: String = "Codex",
                       status: String = "idle") throws -> Agent {
        let data = try JSONEncoder().encode([
            "id": id, "daemonId": device, "runtimeName": device, "runtimeId": id,
            "name": name, "provider": "codex", "runtimeStatus": online ? "online" : "offline",
            "status": online ? status : "offline"
        ])
        return try JSONDecoder().decode(Agent.self, from: data)
    }

    func testOnlineFirstWithSameNameAndDistinctIDs() throws {
        let offline = try agent("a", device: "mbp", online: false)
        let online = try agent("b", device: "MacMini", online: true)
        let groups = MachineGroup.group(runtimes: [], agents: [offline, online])
        XCTAssertEqual(groups.map(\.displayName), ["MacMini", "mbp"])
        XCTAssertEqual(groups.flatMap(\.agents).map(\.id), ["b", "a"])
        XCTAssertEqual(offline.label, "Codex")
        XCTAssertEqual(online.label, offline.label)
    }

    func testSharedAndMixedStatus() throws {
        let a = try agent("a", device: "mini", online: true)
        let b = try agent("b", device: "mini", online: true, name: "Build helper")
        let c = try agent("c", device: "mini", online: false)
        let d = try agent("d", device: "mini", online: true, status: "working")
        XCTAssertEqual(b.label, "Build helper")
        XCTAssertEqual(MachineGroup.group(runtimes: [], agents: [a, b]).first?.sharedStatus, "online · idle")
        XCTAssertEqual(MachineGroup.group(runtimes: [], agents: [c]).first?.sharedStatus, "offline")
        XCTAssertNil(MachineGroup.group(runtimes: [], agents: [a, c]).first?.sharedStatus)
        XCTAssertNil(MachineGroup.group(runtimes: [], agents: [a, d]).first?.sharedStatus)
        XCTAssertEqual(MachineGroup.group(runtimes: [], agents: [a, b, c]).count, 1)
    }
}
