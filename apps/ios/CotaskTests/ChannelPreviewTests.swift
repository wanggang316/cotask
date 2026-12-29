import SwiftUI
import XCTest
@testable import Cotask

final class ChannelPreviewTests: XCTestCase {
    @MainActor
    func testPreviewFitsMessageAndPreservesImageRatio() throws {
        let thumbnail = AttachmentThumbnail(
            source: .attachment(id: "file", name: "photo"), maxHeight: 180, fitsFrameToImage: true
        )
        let format = UIGraphicsImageRendererFormat()
        format.scale = 1
        for size in [CGSize(width: 1179, height: 2556), CGSize(width: 500, height: 500),
                     CGSize(width: 720, height: 360), CGSize(width: 80, height: 60)] {
            let image = UIGraphicsImageRenderer(size: size, format: format).image { context in
                context.fill(CGRect(origin: .zero, size: size))
            }
            for width: CGFloat in [140, 320] {
                let renderer = ImageRenderer(content: thumbnail.preview(image))
                renderer.proposedSize = ProposedViewSize(width: width, height: nil)
                renderer.scale = 3
                let frame = try XCTUnwrap(renderer.uiImage).size
                let scale = min(1, width / size.width, 180 / size.height)
                XCTAssertEqual(frame.width, size.width * scale, accuracy: 0.5, "\(size) in \(width)")
                XCTAssertEqual(frame.height, size.height * scale, accuracy: 0.5, "\(size) in \(width)")
            }
        }
    }

    func testBotCharterAndMemoryDecoding() throws {
        let charterJSON = Data(#"{"projectId":"p1","purpose":"Manage board","howIWork":"Summarize first","neverRules":"Never force push","version":3,"onboardingState":"done"}"#.utf8)
        let charter = try JSONDecoder().decode(BotCharter.self, from: charterJSON)
        XCTAssertEqual(charter.projectId, "p1")
        XCTAssertEqual(charter.purpose, "Manage board")
        XCTAssertEqual(charter.neverRules, "Never force push")
        XCTAssertEqual(charter.version, 3)

        let memoryJSON = Data(#"{"version":2,"facts":[{"id":"f1","projectId":"p1","content":"Freeze Fridays","createdAt":"2026-12-01T00:00:00Z"}],"topics":[{"slug":"deploy","title":"Deploys","updatedAt":"2026-12-01T00:00:00Z"}]}"#.utf8)
        let memory = try JSONDecoder().decode(BotMemorySnapshot.self, from: memoryJSON)
        XCTAssertEqual(memory.version, 2)
        XCTAssertEqual(memory.facts.count, 1)
        XCTAssertEqual(memory.facts[0].content, "Freeze Fridays")
        XCTAssertEqual(memory.topics.first?.slug, "deploy")
    }
}
