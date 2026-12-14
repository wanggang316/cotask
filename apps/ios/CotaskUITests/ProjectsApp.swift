import SwiftUI

/// Run the real project list with a local team and no server or login.
@main
struct ProjectsApp: App {
    @State private var store = AppStore()

    init() {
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
        StubURLProtocol.script(stream: [.init(404)], projects: .init(200, projects), replies: [
            "/api/projects/a/bot": .init(200, "{}"), "/api/projects/a/channel": empty,
            "/api/projects/b/bot": .init(200, "{}"),
            "/api/projects/b/channel": .init(200, "[\(messages)]"),
            "/api/notifications": empty,
            "/api/notifications/count": .init(200, #"{"unread":0,"needsInput":0}"#),
            "/api/tasks": empty, "/api/labels": empty, "/api/schedules": empty,
            "/api/projects/a/states": empty, "/api/projects/b/states": empty,
            "/api/projects/b/repos": empty, "/api/agents": empty, "/api/skills": empty,
            "/api/runtimes": empty,
            "/api/schedules/preview": .init(200, #"{"times":["2026-12-15T01:00:00Z"]}"#)
        ])
        URLProtocol.registerClass(StubURLProtocol.self)
    }

    var body: some Scene {
        WindowGroup {
            let user = User(id: "u", email: "alex@example.com", name: "Alex", avatarUrl: nil,
                            createdAt: "", updatedAt: "")
            MainTabView(user: user)
                .environment(store)
                .onAppear {
                    let role: TeamRole = CommandLine.arguments.contains("-member") ? .member : .owner
                    let team = Team(id: "t", name: "Studio", slug: "studio", createdAt: "", updatedAt: "", role: role)
                    store.phase = .authenticated(user)
                    store.teams = [team]
                    store.teamPhase = .selected(team)
                    store.data.query.projectId = "a"
                }
        }
    }
}
