import Foundation

struct PendingMessage: Identifiable, Codable {
    enum Status: String, Codable { case sending, failed, unknown }

    let id: UUID
    let createdAt: Date
    var text: String
    var files: [PickedFile]
    var status: Status
    var uploaded: [UUID: String] = [:]

    func save(in directory: URL) async throws {
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let data = try PropertyListEncoder().encode(self)
        try data.write(to: directory.appending(path: id.uuidString), options: [.atomic, .completeFileProtection])
    }

    static func restore(from directory: URL) throws -> [Self] {
        guard FileManager.default.fileExists(atPath: directory.path) else { return [] }
        let urls = try FileManager.default.contentsOfDirectory(at: directory, includingPropertiesForKeys: nil)
        return try urls.filter { UUID(uuidString: $0.lastPathComponent) != nil }.map { url in
            var item = try PropertyListDecoder().decode(Self.self, from: Data(contentsOf: url))
            // The app may have stopped between the server commit and the receipt.
            if item.status == .sending { item.status = .unknown }
            return item
        }.sorted { $0.createdAt < $1.createdAt }
    }
}
