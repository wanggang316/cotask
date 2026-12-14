import Foundation

/// A machine of a user with one agent CLI: where agents run.
struct Runtime: Decodable, Hashable, Identifiable {
    let id: String
    let daemonId: String
    /// The name of the machine: the name a person gave it, or else its device name.
    let name: String
    /// The name that the daemon reports for its machine.
    let deviceName: String
    /// The kind of the machine that the daemon reports (macbook, mac-mini,
    /// imac, mac-studio, mac-pro, mac, laptop, pc, server) and its OS
    /// (macos, linux, windows); empty when not known.
    let deviceKind: String
    let deviceOs: String
    let provider: String
    let version: String
    /// "online" or "offline".
    let status: String
    /// The machine has a token from a connect command, which a person can revoke.
    let connected: Bool
    let lastSeenAt: String?

    enum CodingKeys: String, CodingKey { case id, daemonId, name, deviceName, deviceKind, deviceOs, provider, version, status, connected, lastSeenAt }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String { ((try? c.decodeIfPresent(String.self, forKey: key)) ?? nil) ?? "" }
        id = try c.decode(String.self, forKey: .id)
        daemonId = text(.daemonId)
        name = text(.name)
        deviceName = text(.deviceName)
        deviceKind = text(.deviceKind)
        deviceOs = text(.deviceOs)
        provider = text(.provider)
        version = text(.version)
        status = text(.status)
        connected = ((try? c.decodeIfPresent(Bool.self, forKey: .connected)) ?? nil) ?? false
        lastSeenAt = (try? c.decodeIfPresent(String.self, forKey: .lastSeenAt)) ?? nil
    }

    var isOnline: Bool { status == "online" }
}

/// A machine and what runs on it. The server registers one runtime for each
/// agent CLI of a machine; a machine is all the runtimes of one daemon id.
struct MachineGroup: Identifiable {
    let id: String
    var name: String
    /// The runtimes of the user on the machine; empty for a machine of another user.
    var runtimes: [Runtime] = []
    var agents: [Agent] = []
    var isOnline = false
    /// The kind of the machine and its OS; empty when not known.
    var kind = ""
    var os = ""

    /// The machine belongs to the user, who can rename or disconnect it.
    var isMine: Bool { !runtimes.isEmpty }
    var isConnected: Bool { runtimes.contains { $0.connected } }
    var deviceName: String { runtimes.first { !$0.deviceName.isEmpty }?.deviceName ?? "" }
    private var nameSuffix = ""
    var displayName: String {
        let base = name.isEmpty ? (deviceName.isEmpty ? id : deviceName) : name
        return base + nameSuffix
    }

    /// The latest time that a runtime of the machine checked in.
    var lastSeenAt: String? { runtimes.compactMap(\.lastSeenAt).max() }

    /// A mixed group shows status beside each agent instead.
    var sharedStatus: String? {
        guard let first = agents.first else { return isOnline ? "online" : "offline" }
        let status = first.displayStatus
        return agents.dropFirst().allSatisfy { $0.displayStatus == status } ? status : nil
    }

    /// Keep server order within each availability group.
    static func group(runtimes: [Runtime], agents: [Agent]) -> [MachineGroup] {
        var groups: [MachineGroup] = []
        var index: [String: Int] = [:]
        func slot(_ key: String, _ name: String) -> Int {
            if let i = index[key] { return i }
            groups.append(MachineGroup(id: key, name: name))
            index[key] = groups.count - 1
            return groups.count - 1
        }
        for runtime in runtimes {
            let i = slot(runtime.daemonId, runtime.name)
            groups[i].runtimes.append(runtime)
            if groups[i].kind.isEmpty { groups[i].kind = runtime.deviceKind }
            if groups[i].os.isEmpty { groups[i].os = runtime.deviceOs }
            groups[i].isOnline = groups[i].isOnline || runtime.isOnline
        }
        for agent in agents {
            // An agent from an older server has no daemon id: its runtime stands in.
            let key = agent.daemonId.isEmpty ? "runtime:\(agent.runtimeId)" : agent.daemonId
            let i = slot(key, agent.runtimeName)
            groups[i].agents.append(agent)
            if groups[i].kind.isEmpty { groups[i].kind = agent.machineKind }
            if groups[i].os.isEmpty { groups[i].os = agent.machineOs }
            if !groups[i].isMine {
                groups[i].isOnline = groups[i].isOnline || agent.isOnline
            }
        }
        // Keep the editable name intact. Extend the ID suffix only when short codes collide.
        let byName = Dictionary(grouping: groups.indices) { groups[$0].displayName }
        // Reserve custom names before assigning codes in a stable order.
        var reserved = Set(byName.keys)
        for (name, indices) in byName.sorted(by: { $0.key < $1.key }) where indices.count > 1 {
            var length = 4
            while Set(indices.map { groups[$0].id.suffix(length) }).count < indices.count {
                length += 1
            }
            for i in indices.sorted(by: { groups[$0].id < groups[$1].id }) {
                let code = " · \(groups[i].id.suffix(length))"
                var suffix = code
                var number = 2
                while !reserved.insert(name + suffix).inserted {
                    suffix = "\(code)-\(number)"
                    number += 1
                }
                groups[i].nameSuffix = suffix
            }
        }
        return groups.sorted { $0.isOnline && !$1.isOnline }
    }
}

extension MachineGroup {
    /// The SF Symbol of the machine by its kind; a generic computer when the
    /// kind is not known.
    var symbolName: String {
        switch kind {
        case "macbook", "laptop": return "laptopcomputer"
        case "mac-mini": return "macmini"
        case "imac": return "desktopcomputer"
        case "mac-studio": return "macstudio"
        case "mac-pro": return "macpro.gen3"
        case "pc": return "pc"
        case "server": return "server.rack"
        default: return "display"
        }
    }

    /// What the machine is, in words: "Mac mini", "Linux server", "Windows PC".
    var kindLabel: String {
        let names = [
            "macbook": "MacBook", "mac-mini": "Mac mini", "imac": "iMac", "mac-studio": "Mac Studio",
            "mac-pro": "Mac Pro", "mac": "Mac", "laptop": "laptop", "pc": "PC", "server": "server",
        ]
        let system = ["macos": "macOS", "linux": "Linux", "windows": "Windows"][os]
        guard let name = names[kind] else { return system.map { "\($0) machine" } ?? "Machine" }
        // A Mac says its kind, which already says macOS.
        if kind.hasPrefix("mac") || kind == "imac" { return name }
        guard let system else { return name.prefix(1).uppercased() + name.dropFirst() }
        return "\(system) \(name)"
    }
}

/// The code of a connect command: it works one time, until `expiresAt`.
struct ConnectCode: Decodable {
    let code: String
    let expiresAt: String
}

/// One turn of an agent, for its activity list.
struct AgentJob: Decodable, Hashable, Identifiable {
    let id: String
    let kind: String
    let status: String
    let role: String
    let taskId: String?
    let taskIdentifier: String
    let taskTitle: String
    let chatSessionId: String?
    let failureReason: String
    let inputTokens: Int
    let outputTokens: Int
    let createdAt: String

    enum CodingKeys: String, CodingKey {
        case id, kind, status, role, taskId, taskIdentifier, taskTitle, chatSessionId, failureReason
        case inputTokens, outputTokens, createdAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String { ((try? c.decodeIfPresent(String.self, forKey: key)) ?? nil) ?? "" }
        func int(_ key: CodingKeys) -> Int { ((try? c.decodeIfPresent(Int.self, forKey: key)) ?? nil) ?? 0 }
        id = try c.decode(String.self, forKey: .id)
        kind = text(.kind)
        status = text(.status)
        role = text(.role)
        taskId = (try? c.decodeIfPresent(String.self, forKey: .taskId)) ?? nil
        taskIdentifier = text(.taskIdentifier)
        taskTitle = text(.taskTitle)
        chatSessionId = (try? c.decodeIfPresent(String.self, forKey: .chatSessionId)) ?? nil
        failureReason = text(.failureReason)
        inputTokens = int(.inputTokens)
        outputTokens = int(.outputTokens)
        createdAt = text(.createdAt)
    }
}

/// What an agent did in the last days.
struct AgentUsage: Decodable {
    let days: Int
    let turns: Int
    let completed: Int
    let failed: Int
    let inputTokens: Int
    let outputTokens: Int
    let cacheReadTokens: Int
    let cacheWriteTokens: Int
}

/// The fields of an agent that a person sets. Nil fields are not sent.
struct AgentInput: Encodable {
    var name: String?
    var description: String?
    var instructions: String?
    var runtimeId: String?
    var model: String?
    var maxConcurrentTasks: Int?
    /// "private" or "team".
    var visibility: String?
}

extension Agent {
    /// What the agent does now, in words.
    var statusText: String {
        switch status {
        case "archived": return "archived"
        case "offline": return "offline"
        case "working":
            return queuedTasks > 0 ? "working, \(queuedTasks) queued" : "working on \(runningTasks)"
        default:
            return queuedTasks > 0 ? "\(queuedTasks) queued" : "idle"
        }
    }
}

/// The address of the server for a connect command: the API address without `/api`.
var serverAddress: String {
    var url = apiBaseURL
    while url.hasSuffix("/") { url.removeLast() }
    if url.hasSuffix("/api") { url.removeLast(4) }
    return url
}

/// A large number, short: 1.2k, 3.4M.
func compactNumber(_ n: Int) -> String {
    switch n {
    case 1_000_000...: return String(format: "%.1fM", Double(n) / 1_000_000)
    case 1_000...: return String(format: "%.1fk", Double(n) / 1_000)
    default: return String(n)
    }
}
