import Foundation

// MARK: - The bot and the channel of a project (ADR 0015)

/// One entry of the channel of a project: a message of a person or of the
/// bot, something the bot did, a notice that woke it, a turn of the bot, or
/// a change of the settings that the bot proposes.
struct ChannelEvent: Decodable, Hashable, Identifiable {
    let seq: Int
    let type: String
    let payload: [String: JSONValue]
    /// The name of the person of the event; empty for the bot and the server.
    let author: String
    let createdAt: String

    var id: Int { seq }

    /// The files that a person added to a message.
    var files: [Attachment] {
        guard case .array(let list)? = payload["files"] else { return [] }
        return list.compactMap { item in
            guard case .object(let f) = item, !f.str("id").isEmpty else { return nil }
            let name = f.str("name")
            return Attachment(
                id: f.str("id"),
                name: name.isEmpty ? "file" : name,
                contentType: f.str("contentType"),
                size: f.int("size")
            )
        }
    }

    enum CodingKeys: String, CodingKey { case seq, type, payload, author, createdAt }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        seq = try c.decode(Int.self, forKey: .seq)
        type = try c.decode(String.self, forKey: .type)
        payload = ((try? c.decodeIfPresent([String: JSONValue].self, forKey: .payload)) ?? nil) ?? [:]
        author = ((try? c.decodeIfPresent(String.self, forKey: .author)) ?? nil) ?? ""
        createdAt = ((try? c.decodeIfPresent(String.self, forKey: .createdAt)) ?? nil) ?? ""
    }
}

/// What the bot of a project needs from a person.
struct ProjectBotAsk: Decodable, Hashable {
    /// waiting | escalate
    let status: String
    let text: String
    let options: [String]
    let recommended: Int

    enum CodingKeys: String, CodingKey { case status, text, options, recommended }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        status = ((try? c.decodeIfPresent(String.self, forKey: .status)) ?? nil) ?? ""
        text = ((try? c.decodeIfPresent(String.self, forKey: .text)) ?? nil) ?? ""
        options = ((try? c.decodeIfPresent([String].self, forKey: .options)) ?? nil) ?? []
        recommended = ((try? c.decodeIfPresent(Int.self, forKey: .recommended)) ?? nil) ?? 0
    }
}

/// Who the bot of a project is, and whether it works, pauses or asks.
struct ProjectBot: Decodable, Hashable {
    let agentId: String?
    let agentName: String
    let working: Bool
    /// Why the bot pauses; empty when it does not.
    let paused: String
    let limited: Bool
    let ask: ProjectBotAsk?

    enum CodingKeys: String, CodingKey { case agentId, agentName, working, paused, limited, ask }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        agentId = (try? c.decodeIfPresent(String.self, forKey: .agentId)) ?? nil
        agentName = ((try? c.decodeIfPresent(String.self, forKey: .agentName)) ?? nil) ?? ""
        working = ((try? c.decodeIfPresent(Bool.self, forKey: .working)) ?? nil) ?? false
        paused = ((try? c.decodeIfPresent(String.self, forKey: .paused)) ?? nil) ?? ""
        limited = ((try? c.decodeIfPresent(Bool.self, forKey: .limited)) ?? nil) ?? false
        ask = (try? c.decodeIfPresent(ProjectBotAsk.self, forKey: .ask)) ?? nil
    }

    /// The name to show for the bot.
    var name: String { agentName.isEmpty ? "Bot" : agentName }
}
