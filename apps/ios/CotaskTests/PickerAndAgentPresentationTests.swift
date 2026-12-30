import SwiftUI
import XCTest
@testable import Cotask

final class PickerAndAgentPresentationTests: XCTestCase {
    private func agent(_ id: String, device: String, online: Bool, name: String = "Codex",
                       status: String = "idle", daemonID: String? = nil) throws -> Agent {
        let data = try JSONEncoder().encode([
            "id": id, "daemonId": daemonID ?? device, "runtimeName": device, "runtimeId": id,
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

    @MainActor
    func testSelectionUsesIDsAndPreservesHandlerValues() throws {
        let a = try agent("a", device: "mbp", online: false)
        let b = try agent("b", device: "mini", online: true)
        var id = a.id
        let binding = Binding(get: { id }, set: { id = $0 })
        let picker = AgentPicker(title: "Agent", agents: [a, b], selection: binding)
        XCTAssertEqual(picker.selected, a)
        binding.wrappedValue = picker.value(for: b)
        XCTAssertEqual(picker.selected, b)

        let handler = AgentPicker(title: "Handler", agents: [a, b], selection: binding, isHandler: true)
        binding.wrappedValue = "owner"
        XCTAssertNil(handler.selected)
        binding.wrappedValue = handler.value(for: a)
        XCTAssertEqual(id, "agent:a")
        XCTAssertEqual(handler.selected, a)
    }

    @MainActor
    func testProviderMarksAndFallback() {
        XCTAssertEqual(AgentIconTile(provider: " Codex ").mark?.name, "AgentCodex")
        XCTAssertEqual(AgentIconTile(provider: "claude-code").mark?.name, "AgentClaude")
        XCTAssertNil(AgentIconTile(provider: "custom").mark)
    }

    @MainActor
    func testChannelMarksAreCenteredAtLineAndMessageSize() throws {
        for size in [18, 22] {
            for provider in ["codex", "claude"] {
                let tile = AgentIconTile(provider: provider, size: CGFloat(size), circle: true)
                let renderer = ImageRenderer(content: tile.background(Color.white))
                renderer.scale = 3
                let image = try XCTUnwrap(renderer.cgImage)
                let width = size * 3
                XCTAssertEqual(image.width, width)
                XCTAssertEqual(image.height, width)
                let context = try XCTUnwrap(CGContext(
                    data: nil, width: width, height: width, bitsPerComponent: 8, bytesPerRow: width * 4,
                    space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
                ))
                context.draw(image, in: CGRect(x: 0, y: 0, width: width, height: width))
                let bytes = try XCTUnwrap(context.data).assumingMemoryBound(to: UInt8.self)
                // Only count the colored mark, excluding the neutral avatar background.
                let pixels = (0..<(width * width)).filter {
                    abs(Int(bytes[$0 * 4]) - Int(bytes[$0 * 4 + 2])) > 45
                }
                for axis in [pixels.map { $0 % width }, pixels.map { $0 / width }] {
                    let low = try XCTUnwrap(axis.min())
                    let high = try XCTUnwrap(axis.max())
                    XCTAssertGreaterThan(high - low + 1, width * 2 / 3, provider)
                    XCTAssertGreaterThan(low, 0, provider)
                    XCTAssertEqual(low, width - high - 1, accuracy: 2, provider)
                }
            }
        }
    }

    func testHistoricalEventsDoNotInheritTheNewOwner() throws {
        let role = try JSONDecoder().decode(RoomRole.self, from: Data(
            #"{"role":"owner","agentId":"new","agentName":"Release helper","agentProvider":"codex"}"#.utf8
        ))
        func event(_ type: String, _ payload: [String: String]) throws -> RoomEvent {
            let data = try JSONSerialization.data(withJSONObject: [
                "taskId": "task", "seq": 1, "type": type, "payload": payload
            ])
            return try JSONDecoder().decode(RoomEvent.self, from: data)
        }
        for old in [
            try event("turn_started", ["role": "owner", "agentId": "old"]),
            try event("turn_finished", ["role": "owner", "status": "failed"]),
            try event("message", ["by": "owner", "text": "Ready"]),
            try event("delivery", ["role": "owner"])
        ] {
            let display = old.agentDisplay(in: [role])
            XCTAssertEqual(display.title, "Owner")
            XCTAssertNil(display.provider)
        }
        let current = try event("turn_started", ["role": "owner", "agentId": "new"])
        XCTAssertEqual(current.agentDisplay(in: [role]).title, "Owner · Release helper")
        XCTAssertEqual(current.agentDisplay(in: [role]).provider, "codex")
    }

    func testStateTableDeliveryUsesTheAgentInTheRoleKey() throws {
        let role = try JSONDecoder().decode(RoomRole.self, from: Data(
            #"{"role":"agent_a","label":"Review","agentId":"a","agentName":"Helper","agentProvider":"claude"}"#.utf8
        ))
        let delivery = try JSONDecoder().decode(RoomEvent.self, from: Data(
            #"{"taskId":"t","seq":1,"type":"delivery","payload":{"role":"agent_a"}}"#.utf8
        ))
        let display = delivery.agentDisplay(in: [role])
        XCTAssertEqual(display.title, "Review · Helper")
        XCTAssertEqual(display.provider, "claude")
    }

    @MainActor
    func testDuplicateDeviceNamesStayDistinctAfterSelectionAndReordering() throws {
        let a = try agent("a", device: "Mac", online: true, daemonID: "abc1ffff")
        let b = try agent("b", device: "Mac", online: true, daemonID: "abc2ffff")
        let groups = MachineGroup.group(runtimes: [], agents: [a, b])
        let names = groups.map(\.displayName)
        XCTAssertEqual(names, ["Mac · 1ffff", "Mac · 2ffff"])
        XCTAssertEqual(groups.map(\.name), ["Mac", "Mac"])
        XCTAssertEqual(MachineGroup.group(runtimes: [], agents: [b, a]).map(\.displayName), names.reversed())
        XCTAssertEqual(MachineGroup.group(runtimes: [], agents: [a]).first?.displayName, "Mac")
        var id = a.id
        let binding = Binding(get: { id }, set: { id = $0 })
        let picker = AgentPicker(title: "Agent", agents: [a, b], selection: binding)
        XCTAssertEqual(picker.selectedDevice(in: groups), "Mac · 1ffff")
        binding.wrappedValue = picker.value(for: b)
        XCTAssertEqual(picker.selectedDevice(in: groups), "Mac · 2ffff")
        XCTAssertEqual(picker.selected?.id, "b")
    }

    @MainActor
    func testDeviceCodesRespectCustomNamesAndSelection() throws {
        let a = try agent("a", device: "Mac", online: true, daemonID: "aaaaffff")
        let b = try agent("b", device: "Mac", online: true, daemonID: "bbbbeeee")
        let c = try agent("c", device: "Mac · ffff", online: true, daemonID: "ccccdddd")
        let agents = [a, b, c]
        let groups = MachineGroup.group(runtimes: [], agents: agents)
        let names = groups.map(\.displayName)
        XCTAssertEqual(Set(names).count, 3)
        XCTAssertEqual(names.last, c.runtimeName)
        XCTAssertEqual(MachineGroup.group(runtimes: [], agents: [c, b, a]).map(\.displayName), names.reversed())
        var id = a.id
        let binding = Binding(get: { id }, set: { id = $0 })
        let picker = AgentPicker(title: "Agent", agents: agents, selection: binding)
        for group in groups {
            let row = try XCTUnwrap(group.agents.first)
            binding.wrappedValue = picker.value(for: row)
            XCTAssertEqual(picker.selected?.id, row.id)
            XCTAssertEqual(picker.selectedDevice(in: groups), group.displayName)
        }
    }

    func testDeviceCodesWhenTheFullIDIsReserved() throws {
        let agents = try zip(["a", "b", "c", "d"], ["Mac", "Mac", "Mac · a", "Mac · a-2"]).map { id, name in
            try agent(id, device: name, online: true, daemonID: id)
        }
        let groups = MachineGroup.group(runtimes: [], agents: agents)
        XCTAssertEqual(Set(groups.map(\.displayName)).count, 4)
        XCTAssertEqual(groups.suffix(2).map(\.displayName), ["Mac · a", "Mac · a-2"])
    }

    func testSpokenLabelIncludesTheProviderOnlyWhenNeeded() throws {
        let custom = try agent("a", device: "Mac", online: true, name: "Helper")
        let standard = try agent("b", device: "Mac", online: true)
        XCTAssertEqual(custom.spokenLabel, "Helper, codex")
        XCTAssertEqual(custom.label, "Helper")
        XCTAssertEqual(standard.spokenLabel, "Codex")
    }
}

final class IssueGroupTests: XCTestCase {
    func testDraftStaysSeparateBeforeProjectStatesLoad() throws {
        let input = """
        [{"id":"1","number":1,"identifier":"A-1","title":"First","status":"backlog","state":"Draft"},
         {"id":"2","number":2,"identifier":"A-2","title":"Second","status":"backlog","state":"Backlog"},
         {"id":"3","number":3,"identifier":"B-3","title":"Third","status":"backlog","state":"Draft"}]
        """
        let tasks = try JSONDecoder().decode([Task].self, from: Data(input.utf8))
        let groups = issueGroups(tasks)
        XCTAssertEqual(groups.map(\.title), ["Backlog", "Draft"])
        XCTAssertEqual(groups.map { $0.tasks.map(\.identifier) }, [["A-2"], ["A-1", "B-3"]])
    }
}

final class RoomTimelineAndCloseGuardTests: XCTestCase {
    func testPassiveRoomEventsExposeVisiblePresentation() throws {
        let escalationData = Data(
            #"{"taskId":"t1","seq":4,"type":"external_escalation","payload":{"text":"Untrusted reviewer commented on PR #9"}}"#.utf8
        )
        let escalation = try JSONDecoder().decode(RoomEvent.self, from: escalationData)
        let escPres = try XCTUnwrap(escalation.passivePresentation)
        XCTAssertEqual(escPres.kind, .externalEscalation)
        XCTAssertEqual(escPres.title, "External escalation")
        XCTAssertEqual(escPres.body, "Untrusted reviewer commented on PR #9")

        let statusData = Data(
            #"{"taskId":"t1","seq":5,"type":"mail_status","payload":{"subject":"Deploy check","body":"Staging is green"}}"#.utf8
        )
        let mailStatus = try JSONDecoder().decode(RoomEvent.self, from: statusData)
        let mailPres = try XCTUnwrap(mailStatus.passivePresentation)
        XCTAssertEqual(mailPres.kind, .mailStatus)
        XCTAssertEqual(mailPres.title, "Status update: Deploy check")
        XCTAssertEqual(mailPres.body, "Staging is green")

        let regular = try JSONDecoder().decode(RoomEvent.self, from: Data(
            #"{"taskId":"t1","seq":6,"type":"message","payload":{"text":"hi"}}"#.utf8
        ))
        XCTAssertNil(regular.passivePresentation)
    }

    func testTaskMovePayloadEncodesForceAndCloseReason() throws {
        let plain = try JSONSerialization.jsonObject(
            with: try JSONEncoder().encode(TaskMovePayload(stateId: "st-done"))
        ) as? [String: Any]
        XCTAssertEqual(plain?["stateId"] as? String, "st-done")
        XCTAssertNil(plain?["force"])
        XCTAssertNil(plain?["closeReason"])

        let forced = try JSONSerialization.jsonObject(
            with: try JSONEncoder().encode(TaskMovePayload(stateId: "st-done", force: true, closeReason: "Superseded"))
        ) as? [String: Any]
        XCTAssertEqual(forced?["stateId"] as? String, "st-done")
        XCTAssertEqual(forced?["force"] as? Bool, true)
        XCTAssertEqual(forced?["closeReason"] as? String, "Superseded")
    }

    func testScheduleDecodesAndEncodesAgentId() throws {
        let json = """
        {"id":"sc1","projectId":"p1","name":"Check","instructions":"Run","mode":"run_only",
         "status":"active","pausedReason":"","initialStateId":null,"titleTemplate":"",
         "agentId":"ag-owned","precheckCmd":"echo ok","precheckTimeoutSec":30,
         "runsIn":"channel","resultsTo":"channel","createdBy":"u1","triggers":[],"nextRunAt":null,"lastRun":null}
        """
        let decoded = try JSONDecoder().decode(Schedule.self, from: Data(json.utf8))
        XCTAssertEqual(decoded.agentId, "ag-owned")

        let withAgent = ScheduleInput(
            projectId: "p1", mode: "run_only", name: "Check", instructions: "Run",
            initialStateId: nil, titleTemplate: "", agentId: "ag-owned", precheckCmd: "echo ok",
            runsIn: "channel", resultsTo: "channel", triggers: []
        )
        let obj1 = try JSONSerialization.jsonObject(with: try JSONEncoder().encode(withAgent)) as? [String: Any]
        XCTAssertEqual(obj1?["agentId"] as? String, "ag-owned")

        let cleared = ScheduleInput(
            projectId: nil, mode: nil, name: "Check", instructions: "Run",
            initialStateId: nil, titleTemplate: "", agentId: nil, precheckCmd: "",
            runsIn: "channel", resultsTo: "channel", triggers: []
        )
        let obj2 = try JSONSerialization.jsonObject(with: try JSONEncoder().encode(cleared)) as? [String: Any]
        XCTAssertTrue(obj2?["agentId"] is NSNull)
    }

    func testLarkBindingDecodesAndEncodesProjectId() throws {
        let json = """
        {"id":"lb1","name":"Eng Bot","appId":"cli_1","region":"feishu","agentId":"ag1","projectId":"p1","status":"active","webhookUrl":"https://example.com/api/lark/events"}
        """
        let binding = try JSONDecoder().decode(LarkBinding.self, from: Data(json.utf8))
        XCTAssertEqual(binding.projectId, "p1")
        XCTAssertEqual(binding.agentId, "ag1")

        let input = LarkBindingInput(
            name: "Eng Bot",
            appId: "cli_1",
            appSecret: "sec",
            verificationToken: "vt",
            encryptKey: nil,
            defaultChatId: nil,
            region: "feishu",
            agentId: "ag1",
            projectId: "p1"
        )
        let encoded = try JSONSerialization.jsonObject(with: try JSONEncoder().encode(input)) as? [String: Any]
        XCTAssertEqual(encoded?["projectId"] as? String, "p1")

        let pinPatch = try JSONSerialization.jsonObject(with: try JSONEncoder().encode(LarkBindingPatch(projectId: "p2"))) as? [String: Any]
        XCTAssertEqual(pinPatch?["projectId"] as? String, "p2")

        let clearPatch = try JSONSerialization.jsonObject(with: try JSONEncoder().encode(LarkBindingPatch(projectId: nil))) as? [String: Any]
        XCTAssertTrue(clearPatch?["projectId"] is NSNull)
    }

    @MainActor
    func testBotOutputChatIdDecodingMergingAndChannelStoreFiltering() throws {
        let homeDecoded = try JSONDecoder().decode(BotOutput.self, from: Data(
            #"{"jobId":"j-home","lines":[{"seq":1,"kind":"text","text":"Home line"}]}"#.utf8
        ))
        XCTAssertEqual(homeDecoded.jobId, "j-home")
        XCTAssertNil(homeDecoded.chatId)

        let emptyChatDecoded = try JSONDecoder().decode(BotOutput.self, from: Data(
            #"{"jobId":"j-home","chatId":"","lines":[{"seq":2,"kind":"step","text":"Check"}]}"#.utf8
        ))
        XCTAssertNil(emptyChatDecoded.chatId)

        let topicDecoded = try JSONDecoder().decode(BotOutput.self, from: Data(
            #"{"jobId":"j-topic","chatId":"chat-a","lines":[{"seq":1,"kind":"text","text":"Topic line"}]}"#.utf8
        ))
        XCTAssertEqual(topicDecoded.jobId, "j-topic")
        XCTAssertEqual(topicDecoded.chatId, "chat-a")

        // Merging matching chatId appends lines; foreign chatId leaves output unchanged.
        let mergedHome = homeDecoded.merging(emptyChatDecoded)
        XCTAssertEqual(mergedHome.lines.map(\.seq), [1, 2])
        XCTAssertEqual(homeDecoded.merging(topicDecoded), homeDecoded)
        XCTAssertEqual(topicDecoded.merging(homeDecoded), topicDecoded)

        // ChannelStore.addOutput ignores SSE frames whose chatId does not match the store's chatId.
        let tempRoot = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        let homeStore = ChannelStore(projectId: "p1", userId: "u1", chatId: nil, root: tempRoot)
        let topicStore = ChannelStore(projectId: "p1", userId: "u1", chatId: "chat-a", root: tempRoot)

        let homeFrame = #"{"jobId":"j-home","lines":[{"seq":1,"kind":"text","text":"Home"}]}"#
        let topicAFrame = #"{"jobId":"j-topic-a","chatId":"chat-a","lines":[{"seq":1,"kind":"text","text":"Topic A"}]}"#
        let topicBFrame = #"{"jobId":"j-topic-b","chatId":"chat-b","lines":[{"seq":1,"kind":"text","text":"Topic B"}]}"#

        homeStore.addOutput(topicAFrame)
        XCTAssertNil(homeStore.output)
        homeStore.addOutput(homeFrame)
        XCTAssertEqual(homeStore.output?.jobId, "j-home")
        homeStore.addOutput(topicBFrame)
        XCTAssertEqual(homeStore.output?.jobId, "j-home")
        XCTAssertEqual(homeStore.output?.lines.map(\.text), ["Home"])

        topicStore.addOutput(homeFrame)
        XCTAssertNil(topicStore.output)
        topicStore.addOutput(topicBFrame)
        XCTAssertNil(topicStore.output)
        topicStore.addOutput(topicAFrame)
        XCTAssertEqual(topicStore.output?.jobId, "j-topic-a")
        XCTAssertEqual(topicStore.output?.chatId, "chat-a")
        XCTAssertEqual(topicStore.output?.lines.map(\.text), ["Topic A"])
    }
}
