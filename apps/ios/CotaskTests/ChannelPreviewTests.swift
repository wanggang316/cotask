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
}
