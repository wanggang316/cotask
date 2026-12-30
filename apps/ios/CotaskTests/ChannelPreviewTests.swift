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

    func testWaitingRoomStatusAndStructuredQuestionsDecoding() throws {
        let taskJSON = Data(#"{"id":"t1","number":1,"identifier":"ENG-1","title":"Rollout","description":"","version":4,"doneMeans":"Smoke pass","waitingNote":"Waiting on Stripe","status":"in_progress","roomStatus":"waiting","priority":2,"position":1.0,"labels":[],"pullRequests":[],"createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z"}"#.utf8)
        let task = try JSONDecoder().decode(Cotask.Task.self, from: taskJSON)
        XCTAssertEqual(task.version, 4)
        XCTAssertEqual(task.doneMeans, "Smoke pass")
        XCTAssertEqual(task.waitingNote, "Waiting on Stripe")
        XCTAssertEqual(task.roomStatus, .waiting)

        let roomJSON = Data(#"{"taskId":"t1","status":"waiting","detail":"Waiting on Stripe","hygieneWarnings":["Task is waiting with no linked wakeup"],"owner":{"agentId":"a1","agentName":"Owner","working":false,"ask":{"status":"escalate","text":"Pick options","questions":[{"id":"q1","question":"Which envs?","options":["staging","prod"],"recommended":0,"multi":true,"answer":[]}]}},"lastSeq":5}"#.utf8)
        let room = try JSONDecoder().decode(Room.self, from: roomJSON)
        XCTAssertEqual(room.status, .waiting)
        XCTAssertEqual(room.hygieneWarnings.count, 1)
        XCTAssertEqual(room.owner?.ask?.questions.count, 1)
        XCTAssertEqual(room.owner?.ask?.questions.first?.multi, true)
        XCTAssertEqual(room.owner?.ask?.questions.first?.options, ["staging", "prod"])
    }

    func testEventWaitAndSchedulePrecheckDecoding() throws {
        let waitJSON = Data(#"{"id":"w1","projectId":"p1","taskId":"t1","kind":"watch_pr","eventPattern":"pr.*","instruction":"Fix CI","status":"active","maxAttempts":2,"attemptCount":1}"#.utf8)
        let wait = try JSONDecoder().decode(EventWait.self, from: waitJSON)
        XCTAssertEqual(wait.kind, "watch_pr")
        XCTAssertEqual(wait.attemptCount, 1)
        XCTAssertEqual(wait.maxAttempts, 2)

        let schedJSON = Data(#"{"id":"s1","projectId":"p1","name":"Daily","instructions":"Check","mode":"run_only","status":"active","pausedReason":"","titleTemplate":"","precheckCmd":"builtin:has_open_prs","precheckTimeoutSec":20,"runsIn":"new","resultsTo":"quiet","triggers":[]}"#.utf8)
        let sched = try JSONDecoder().decode(Schedule.self, from: schedJSON)
        XCTAssertEqual(sched.precheckCmd, "builtin:has_open_prs")
        XCTAssertEqual(sched.precheckTimeoutSec, 20)
        XCTAssertEqual(sched.runsIn, "new")
        XCTAssertEqual(sched.resultsTo, "quiet")
    }
}
