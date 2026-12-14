import Foundation

/// Answers the requests of a `URLSession` from a script of the test, with no
/// network. Each response of the stream is used once, in order; the list of
/// the projects always gives the same answer.
final class StubURLProtocol: URLProtocol {
    struct Reply {
        let status: Int
        let body: String

        init(_ status: Int, _ body: String = "") {
            self.status = status
            self.body = body
        }
    }

    private static let lock = NSLock()
    nonisolated(unsafe) private static var streamReplies: [Reply] = []
    nonisolated(unsafe) private static var projectsReply = Reply(200, "[]")
    nonisolated(unsafe) private static var replies: [String: Reply] = [:]
    nonisolated(unsafe) private static var paths: [String] = []

    /// Sets the script. The stream answers 401 when its replies are used up,
    /// so that a loop that retries ends.
    static func script(stream: [Reply], projects: Reply, replies: [String: Reply] = [:]) {
        lock.withLock {
            streamReplies = stream
            projectsReply = projects
            self.replies = replies
            paths = []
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
            if path.hasSuffix("/projects/stream") {
                return Self.streamReplies.isEmpty ? Reply(401) : Self.streamReplies.removeFirst()
            }
            if path.hasSuffix("/projects") { return Self.projectsReply }
            return Self.replies[path] ?? Reply(404)
        }
        let response = HTTPURLResponse(
            url: request.url!, statusCode: reply.status, httpVersion: "HTTP/1.1", headerFields: nil
        )!
        client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client?.urlProtocol(self, didLoad: Data(reply.body.utf8))
        client?.urlProtocolDidFinishLoading(self)
    }

    override func stopLoading() {}
}
