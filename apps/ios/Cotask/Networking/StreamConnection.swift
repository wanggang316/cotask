import Foundation
import Network
import os

extension Notification.Name {
    /// Asks every open stream to connect again at once: the app came back to
    /// the foreground or the network came back. See ADR 0017.
    static let cotaskStreamWake = Notification.Name("CotaskStreamWake")
}

/// The timing of a stream that opens again after a loss.
struct StreamPolicy {
    /// The first pause after a loss, in seconds. Each further loss doubles it.
    var initialDelay = 1
    /// The longest pause, in seconds.
    var maxDelay = 30
    /// A connection that stays open this long starts the pauses again.
    var stableAfter: Duration = .seconds(10)
    /// The server sends a keepalive every 15 seconds. No bytes for this long
    /// means the connection is half open, so it is closed and opened again.
    var idleTimeout: Duration = .seconds(45)
    /// Spreads the pauses of many clients: ±20 % by default.
    var jitter: (Duration) -> Duration = { $0 * Double.random(in: 0.8...1.2) }
}

/// How a stream ended for good.
enum StreamEnd: Equatable {
    /// The calling task was cancelled.
    case cancelled
    /// The server answered 401 for the login. The auth gate takes over.
    case expired
    /// The server refused the stream with another client error, such as a
    /// project that was deleted. The snapshot was read once.
    case rejected(Int)
}

/// One server-sent events stream that a store follows until its task is
/// cancelled (ADR 0017):
///
/// - every open, but the first when `resyncOnFirstOpen` is false, reads the
///   snapshot again, because events are lost while the stream is down;
/// - a loss pauses 1, 2, 4 … 30 seconds with jitter; a connection that stayed
///   open `stableAfter` starts the pauses again;
/// - no bytes for `idleTimeout` closes a half-open connection;
/// - a wake (foreground, network back) connects again at once;
/// - 401 reports the expiry of the login that opened it, through the same
///   path as REST, and stops; any other 4xx reads the snapshot and stops.
@MainActor
struct StreamConnection {
    let api: APIClient
    let request: () async throws -> URLRequest
    var policy = StreamPolicy()
    var resyncOnFirstOpen = false
    var sleep: (Duration) async throws -> Void = { try await _Concurrency.Task.sleep(for: $0) }
    var now: () -> ContinuousClock.Instant = { ContinuousClock.now }
    var wakes: NotificationCenter = .default
    /// Reads the state that the stream reports changes of.
    let resync: () async -> Void
    /// Called after a loss, before the pause.
    var onLost: () async -> Void = {}
    /// Called with the name and data of each event.
    let onEvent: (_ event: String, _ data: String) async -> Void

    @discardableResult
    func run() async -> StreamEnd {
        var delay = policy.initialDelay
        var opens = 0
        while !_Concurrency.Task.isCancelled {
            var woke = false
            do {
                let streamLogin = api.loginID
                let (bytes, response) = try await api.streamBytes(for: request())
                guard !_Concurrency.Task.isCancelled else { bytes.task.cancel(); return .cancelled }
                guard let http = response as? HTTPURLResponse else { bytes.task.cancel(); throw APIError.unknown }
                if (400..<500).contains(http.statusCode) {
                    bytes.task.cancel()
                    await resync()
                    if http.statusCode == 401 {
                        await api.reportStreamExpiry(loginID: streamLogin)
                        return .expired
                    }
                    return .rejected(http.statusCode)
                }
                guard http.statusCode == 200 else {
                    bytes.task.cancel()
                    throw APIError.server(http.statusCode, "Stream unavailable")
                }
                let openedAt = now()
                opens += 1
                if opens > 1 || resyncOnFirstOpen { await resync() }
                woke = try await read(bytes)
                if _Concurrency.Task.isCancelled { return .cancelled }
                if now() - openedAt >= policy.stableAfter { delay = policy.initialDelay }
            } catch {
                if _Concurrency.Task.isCancelled { return .cancelled }
            }
            if woke {
                delay = policy.initialDelay
                continue
            }
            await onLost()
            if _Concurrency.Task.isCancelled { return .cancelled }
            if await pause(policy.jitter(.seconds(delay))) { delay = policy.initialDelay; continue }
            if _Concurrency.Task.isCancelled { return .cancelled }
            delay = min(delay * 2, policy.maxDelay)
        }
        return .cancelled
    }

    /// Reads the events until the connection ends. Returns whether a wake
    /// closed it.
    private func read(_ bytes: URLSession.AsyncBytes) async throws -> Bool {
        let activity = OSAllocatedUnfairLock(initialState: ContinuousClock.now)
        let woke = OSAllocatedUnfairLock(initialState: false)
        let idle = policy.idleTimeout
        let task = bytes.task
        let center = wakes
        let watchdog = _Concurrency.Task.detached {
            await withTaskGroup(of: Void.self) { group in
                group.addTask {
                    while !_Concurrency.Task.isCancelled {
                        let deadline = activity.withLock { $0 } + idle
                        if ContinuousClock.now >= deadline { break }
                        do { try await _Concurrency.Task.sleep(until: deadline, clock: .continuous) } catch { return }
                    }
                    task.cancel()
                }
                group.addTask {
                    for await _ in center.notifications(named: .cotaskStreamWake) {
                        woke.withLock { $0 = true }
                        task.cancel()
                        return
                    }
                }
                await group.next()
                group.cancelAll()
            }
        }
        defer { watchdog.cancel() }
        var event = ""
        do {
            for try await line in bytes.lines {
                activity.withLock { $0 = ContinuousClock.now }
                if _Concurrency.Task.isCancelled { return false }
                if line.hasPrefix("event:") {
                    event = line.dropFirst("event:".count).trimmingCharacters(in: .whitespaces)
                } else if line.hasPrefix("data:") {
                    // The lines iterator drops the empty line that ends an
                    // event, so an event ends at its data.
                    await onEvent(event, String(line.dropFirst("data:".count)).trimmingCharacters(in: .whitespaces))
                    event = ""
                }
            }
        } catch {
            if woke.withLock({ $0 }) { return true }
            throw error
        }
        return woke.withLock { $0 }
    }

    /// Pauses for the delay. Returns true when a wake ended it early.
    private func pause(_ duration: Duration) async -> Bool {
        let sleep = self.sleep
        let center = wakes
        return await withTaskGroup(of: Bool.self) { group in
            // The injected sleep of a test belongs to the main actor.
            group.addTask { @MainActor in
                do { try await sleep(duration) } catch {}
                return false
            }
            group.addTask {
                for await _ in center.notifications(named: .cotaskStreamWake) { return true }
                return false
            }
            let result = await group.next() ?? false
            group.cancelAll()
            return result
        }
    }
}

/// Posts `cotaskStreamWake` when the network comes back. The app posts it
/// itself when it comes back to the foreground.
final class StreamWaker: @unchecked Sendable {
    static let shared = StreamWaker()

    private let monitor = NWPathMonitor()
    private let satisfied = OSAllocatedUnfairLock(initialState: true)

    func start() {
        monitor.pathUpdateHandler = { [satisfied] path in
            let now = path.status == .satisfied
            let was = satisfied.withLock { old in
                defer { old = now }
                return old
            }
            if now && !was { StreamWaker.wake() }
        }
        monitor.start(queue: DispatchQueue(label: "cotask.stream-waker"))
    }

    static func wake() {
        NotificationCenter.default.post(name: .cotaskStreamWake, object: nil)
    }
}
