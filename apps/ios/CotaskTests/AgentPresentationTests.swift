import SwiftUI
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
}
