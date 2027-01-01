import SwiftUI

/// Run the real project list with a local team and no server or login.
@main
struct ProjectsApp: App {
    @State private var store = AppStore()

    private static var userId: String {
        if CommandLine.arguments.contains("-draft") { return "draft-user" }
        return ProcessInfo.processInfo.environment["CHANNEL_USER"] ?? "u"
    }

    init() {
        if CommandLine.arguments.contains("-unreadableRecord") {
            let directory = PendingMessage.directory(root: .applicationSupportDirectory, userId: Self.userId, projectId: "a")
            try? Data("Incomplete message".utf8).write(to: directory.appending(path: UUID().uuidString))
        }
        let projects = """
        [{"id":"a","key":"ALP","name":"Alpha","description":"","color":"","icon":"","status":"active",
          "taskCounter":0,"position":0,"createdAt":"","updatedAt":""},
         {"id":"b","key":"BET","name":"Beta","description":"","color":"","icon":"","status":"active",
          "taskCounter":0,"position":1,"createdAt":"","updatedAt":""}]
        """
        let messages = (1...30).map { index in
            #"{"seq":\#(index),"type":"message","author":"Alex","payload":{"text":"Message \#(index)"}}"#
        }.joined(separator: ",")
        let empty = StubURLProtocol.Reply(200, "[]")
        let drafts = CommandLine.arguments.contains("-draft")
        if drafts { UserDefaults.standard.removeObject(forKey: "issues.foldedGroups") }
        var sentQuote: String?
        let tasks = """
        [{"id":"1","number":1,"identifier":"ALP-1","title":"Fix export","projectId":"a","stateId":"d","state":"Draft","status":"backlog"},
         {"id":"2","number":2,"identifier":"ALP-2","title":"Improve search","projectId":"a","stateId":"b","state":"Backlog","status":"backlog"}]
        """
        let states = """
        [{"id":"d","name":"Draft","category":"backlog"},{"id":"b","name":"Backlog","category":"backlog","position":1}]
        """
        let showWork = CommandLine.arguments.contains("-ownerWork")
        let bot = showWork
            ? #"{"agentId":"agent","agentName":"Ada","status":"idle","ownerWork":{"1":"active","2":"waiting","3":"failed","4":"queued"}}"#
            : #"{"agentId":"agent","agentName":"Ada","status":"idle"}"#
        let receipt = #"{"seq":1,"type":"message","author":"Alex","payload":{"userId":"draft-user","clientId":"first","by":"user","text":"Export fails on an empty board."}}"#
        let actions = (1...4).map { index in
            #"{"seq":\#(index+4),"type":"action","payload":{"action":"handoff","identifier":"ALP-\#(index)","sourceSeq":\#(index),"part":1,"text":"Handed ALP-\#(index) to the owner for clarification (Draft)"}}"#
        }.joined(separator: ",")
        let channel = showWork ? "[\(receipt),\(actions)]" : """
        [\(receipt),
         {"seq":2,"type":"action","payload":{"action":"handoff","identifier":"ALP-1","sourceSeq":1,"part":1,"text":"Handed ALP-1 to the owner for clarification (Draft)"}}]
        """
        var destination: String?
        StubURLProtocol.script(stream: [.init(404)], projects: .init(200, projects), replies: [
            "/api/projects/a/bot": .init(200, drafts ? bot : "{}"),
            "/api/projects/a/channel": drafts ? .init(200, CommandLine.arguments.contains("-receipt") ? "[\(receipt)]" : channel) : empty,
            "/api/projects/b/bot": .init(200, "{}"),
            "/api/projects/b/channel": .init(200, "[\(messages)]"),
            "/api/notifications": empty,
            "/api/notifications/count": .init(200, #"{"unread":0,"needsInput":0}"#),
            "/api/tasks": drafts ? .init(200, tasks) : empty, "/api/labels": empty, "/api/schedules": empty,
            "/api/projects/a/states": drafts ? .init(200, states) : empty, "/api/projects/b/states": empty,
            "/api/projects/b/repos": empty, "/api/projects/b/resources": empty, "/api/agents": empty, "/api/skills": empty,
            "/api/runtimes": empty,
            "/api/schedules/preview": .init(200, #"{"times":["2026-12-15T01:00:00Z"]}"#)
        ]) { request in
            if CommandLine.arguments.contains("-partial"), request.url?.path == "/api/projects/a/channel" {
                let recovered = CommandLine.arguments.contains("-restored")
                return .init(200, """
                [{"seq":7,"type":"message","payload":{"by":"user","userId":"draft-user","text":"Use CSV. Fix search."},
                  "parts":[{"part":1,"sourceText":"Use CSV.","identifier":"ALP-1","handling":"forwarded","candidates":[]},
                           {"part":2,"sourceText":"Fix search.","identifier":"\(recovered ? "ALP-2" : "")",
                            "handling":"\(recovered ? "handed_off" : "failed")","candidates":[]}]}]
                """)
            }
            if CommandLine.arguments.contains("-routes") {
                switch request.url?.path {
                case "/api/projects/a/channel/routes":
                    guard request.httpMethod == "POST" else { return .init(405) }
                    var data = request.httpBody ?? Data()
                    if let stream = request.httpBodyStream {
                        stream.open()
                        defer { stream.close() }
                        var buffer = [UInt8](repeating: 0, count: 512)
                        let count = stream.read(&buffer, maxLength: buffer.count)
                        if count > 0 { data = Data(buffer.prefix(count)) }
                    }
                    guard let body = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
                          body["sourceSeq"] as? Int == 4, body["part"] as? Int == 1,
                          let target = body["target"] as? String else { return .init(400) }
                    destination = target
                    return .init(200, "{}")
                case "/api/projects/a/channel":
                    let result: String
                    switch destination {
                    case "1": result = #""identifier":"ALP-1","handling":"forwarded","candidates":[]"#
                    case "new": result = #""identifier":"ALP-3","handling":"handed_off","candidates":[]"#
                    default:
                        result = """
                        "identifier":"","handling":"pending","candidates":[
                        {"id":"1","identifier":"ALP-1","title":"Fix export"},
                        {"id":"2","identifier":"ALP-2","title":"Improve search"}]
                        """
                    }
                    return .init(200, """
                    [{"seq":1,"type":"message","payload":{"by":"user","userId":"draft-user","text":"Fix export. Improve search."},
                      "parts":[{"part":1,"sourceText":"Fix export.","identifier":"ALP-1","handling":"handed_off","candidates":[]},
                               {"part":2,"sourceText":"Improve search.","identifier":"ALP-2","handling":"backlog","candidates":[]}]},
                     {"seq":2,"type":"action","payload":{"sourceSeq":1,"part":1,"text":"Duplicate action"}},
                     {"seq":4,"type":"message","payload":{"by":"user","userId":"draft-user","text":"Yes, go ahead."},
                      "parts":[{"part":1,"sourceText":"Yes, go ahead.",\(result)}]}]
                    """)
                default: break
                }
            }
            guard ProcessInfo.processInfo.environment["CHANNEL_USER"] != nil, let url = request.url else { return nil }
            if CommandLine.arguments.contains("-quote") {
                if url.path == "/api/projects/a/bot", CommandLine.arguments.contains("-noBot") {
                    return .init(200, "{}")
                }
                if url.path == "/api/projects/a/channel" {
                    var question = """
                    [\(receipt),
                     {"seq":2,"type":"message","payload":{"by":"owner","identifier":"ALP-1","status":"waiting","sourceSeq":1,
                      "replyTo":1,"quote":"Export fails on an empty board.","text":"Which format?"}}]
                    """
                    if CommandLine.arguments.contains("-splitReply") {
                        question = """
                        [{"seq":1,"type":"message","payload":{"by":"user","userId":"draft-user","text":"Fix index. Fix search."},
                          "parts":[{"part":1,"sourceText":"Fix index.","identifier":"ALP-1","handling":"handed_off","candidates":[]},
                                   {"part":2,"sourceText":"Fix search.","identifier":"ALP-2","handling":"handed_off","candidates":[]}]}]
                        """
                    }
                    if let sentQuote { question = String(question.dropLast()) + ",\(sentQuote)]" }
                    return .init(200, question)
                }
                if url.path.hasPrefix("/api/projects/a/channel/messages/") {
                    let event = """
                    {"seq":3,"type":"message","payload":{"by":"user","userId":"draft-user","clientId":"\(url.lastPathComponent)",
                     "text":"CSV","replyTo":2,"quote":"Which format?","sourceSeq":1,"identifier":"ALP-1"}}
                    """
                    sentQuote = event
                    return .init(200, #"{"accepted":true,"event":\#(event)}"#)
                }
            }
            switch url.path {
            case "/api/projects/a/bot":
                return .init(200, bot)
            case "/api/projects/a/channel": return empty
            case "/api/projects/a/channel/files": return .init(503)
            default: break
            }
            guard url.path.hasPrefix("/api/projects/a/channel/messages/") else { return nil }
            if request.httpMethod == "POST" { return .init(504, delay: 4) }
            let id = url.lastPathComponent
            let event = #"{"seq":1,"type":"message","payload":{"userId":"\#(Self.userId)","clientId":"\#(id)","text":"Plan release"}}"#
            return .init(200, #"{"accepted":true,"event":\#(event)}"#)
        }
        URLProtocol.registerClass(StubURLProtocol.self)
    }

    var body: some Scene {
        WindowGroup {
            let user = User(id: Self.userId, email: "alex@example.com", name: "Alex", avatarUrl: nil,
                            createdAt: "", updatedAt: "")
            MainTabView(user: user)
                .environment(store)
                .task {
                    await store.api.setToken("fixture")
                    let role: TeamRole = CommandLine.arguments.contains("-member") ? .member : .owner
                    let team = Team(id: "t", name: "Studio", slug: "studio", createdAt: "", updatedAt: "", role: role)
                    store.phase = .authenticated(user)
                    store.teams = [team]
                    store.teamPhase = .selected(team)
                    store.data.query.projectId = "a"
                    if CommandLine.arguments.contains("-uploadFailure") {
                        let file = PickedFile(data: Data("Release notes".utf8), name: "notes.txt", contentType: "text/plain")
                        let channel = ChannelStore.open(projectId: "a", userId: user.id)
                        if channel.pending.isEmpty { channel.send("Read this", files: [file]) }
                    }
                }
        }
    }
}
