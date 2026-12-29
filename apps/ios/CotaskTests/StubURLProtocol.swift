import Foundation

/// Answers the requests of a `URLSession` from a script of the test, with no
/// network. Each response of the stream is used once, in order; the list of
/// the projects always gives the same answer.
final class StubURLProtocol: URLProtocol {
    struct Reply {
        let status: Int
        let body: String

        let delay: TimeInterval
        let error: URLError.Code?
        let gate: DispatchGroup?
        /// Keeps the connection open after the body, like a quiet stream.
        let hold: Bool

        init(_ status: Int, _ body: String = "", delay: TimeInterval = 0,
             error: URLError.Code? = nil, gate: DispatchGroup? = nil, hold: Bool = false) {
            self.gate = gate
            self.hold = hold
            self.delay = delay
            self.error = error
            self.status = status
            self.body = body
        }
    }

    nonisolated(unsafe) private static var handler: ((URLRequest) -> Reply?)?
    private static let lock = NSLock()
    nonisolated(unsafe) private static var streamReplies: [Reply] = []
    nonisolated(unsafe) private static var projectsReply = Reply(200, "[]")
    nonisolated(unsafe) private static var replies: [String: Reply] = [:]
    nonisolated(unsafe) private static var paths: [String] = []
    nonisolated(unsafe) private static var verbs: [String] = []
    static var methods: [String] { lock.withLock { verbs } }

    private let stateLock = NSLock()
    private var stopped = false

    /// Sets the script. The stream answers 401 when its replies are used up,
    /// so that a loop that retries ends.
    static func script(stream: [Reply], projects: Reply, replies: [String: Reply] = [:],
                       handler: ((URLRequest) -> Reply?)? = nil) {
        lock.withLock {
            streamReplies = stream
            projectsReply = projects
            self.replies = replies
            self.handler = handler
            paths = []
            verbs = []
        }
    }

    /// The paths of the requests, in order.
    static var requestedPaths: [String] {
        lock.withLock { paths }
    }

    static func session() -> URLSession {
        let config = URLSessionConfiguration.ephemeral
        config.protocolClasses = [StubURLProtocol.self]
        return URLSession(configuration: config)
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        let path = request.url?.path ?? ""
        let reply: Reply = Self.lock.withLock {
            Self.paths.append(path)
            Self.verbs.append(request.httpMethod ?? "")
            if path.hasSuffix("/projects/stream") {
                return Self.streamReplies.isEmpty ? Reply(401) : Self.streamReplies.removeFirst()
            }
            if path.hasSuffix("/projects") { return Self.projectsReply }
            return Self.handler?(request) ?? Self.replies[path] ?? Reply(404)
        }
        if let gate = reply.gate {
            // Leave the URL loading thread free to start other requests.
            gate.notify(queue: .global()) {
                self.deliver(reply)
            }
        } else {
            deliver(reply)
        }
    }

    private func isStopped() -> Bool {
        stateLock.withLock { stopped }
    }

    private func deliver(_ reply: Reply) {
        if reply.delay > 0 { Thread.sleep(forTimeInterval: reply.delay) }
        guard !isStopped() else { return }
        if let error = reply.error {
            client?.urlProtocol(self, didFailWithError: URLError(error))
            return
        }
        // Provide Content-Type so CFNetwork does not hold the response for
        // MIME sniffing when a held stream stays open with fewer than 512 bytes.
        let contentType = request.value(forHTTPHeaderField: "Accept") == "text/event-stream" || reply.hold
            ? "text/event-stream"
            : "application/json"
        let response = HTTPURLResponse(
            url: request.url!,
            statusCode: reply.status,
            httpVersion: "HTTP/1.1",
            headerFields: ["Content-Type": contentType]
        )!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        if !reply.body.isEmpty {
            guard !isStopped() else { return }
            client?.urlProtocol(self, didLoad: Data(reply.body.utf8))
        }
        if reply.hold || isStopped() { return }
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {
        stateLock.withLock { stopped = true }
    }
}
