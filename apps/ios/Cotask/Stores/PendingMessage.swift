import Foundation

struct PendingMessage: Identifiable, Codable {
    enum Status: String, Codable { case sending, failed, unknown }

    let id: UUID
    let createdAt: Date
    var text: String
    var files: [PickedFile]
    var status: Status
    var replyTo: Int?
    var replyPart: Int?
    var uploaded: [UUID: String] = [:]

    func save(in directory: URL) async throws {
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let data = try PropertyListEncoder().encode(self)
        try data.write(to: directory.appending(path: id.uuidString), options: [.atomic, .completeFileProtection])
    }

    static func directory(root: URL, userId: String, projectId: String, chatId: String? = nil) -> URL {
        let base = root.appending(path: "ChannelOutbox").appending(component: userId).appending(component: projectId)
        if let chatId, !chatId.isEmpty {
            return base.appending(component: "chats").appending(component: chatId)
        }
        return base
    }

    static func restore(from directory: URL) throws -> (messages: [Self], hasUnreadableFiles: Bool) {
        guard FileManager.default.fileExists(atPath: directory.path) else { return ([], false) }
        let urls = try FileManager.default.contentsOfDirectory(at: directory, includingPropertiesForKeys: nil)
        let decoder = PropertyListDecoder()
        var messages: [Self] = []
        var hasUnreadableFiles = false
        for url in urls {
            guard let id = UUID(uuidString: url.lastPathComponent) else { continue }
            // A mismatched ID could cause Delete to remove another message.
            guard var item = try? decoder.decode(Self.self, from: Data(contentsOf: url)), item.id == id else {
                hasUnreadableFiles = true
                continue
            }
            // The app may have stopped between the server commit and the receipt.
            if item.status == .sending { item.status = .unknown }
            messages.append(item)
        }
        return (messages.sorted { $0.createdAt < $1.createdAt }, hasUnreadableFiles)
    }
}
