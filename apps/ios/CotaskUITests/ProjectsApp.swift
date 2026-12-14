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
        let empty = StubURLProtocol.Reply(200, "[]")
        StubURLProtocol.script(stream: [.init(404)], projects: .init(200, projects), replies: [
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
            ProjectsView(onSelectProject: {})
                .environment(store)
                .onAppear {
                    let role: TeamRole = CommandLine.arguments.contains("-member") ? .member : .owner
                    store.teamPhase = .selected(Team(id: "t", name: "Team", slug: "team",
                                                    createdAt: "", updatedAt: "", role: role))
                    store.data.query.projectId = "a"
                }
        }
    }
}
