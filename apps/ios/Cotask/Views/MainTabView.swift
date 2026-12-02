import SwiftUI

/// Authenticated shell: Issues / Projects / Chat / Me.
struct MainTabView: View {
    @Environment(AppStore.self) private var store
    let user: User

    @State private var selection: Tab = .issues

    enum Tab: Hashable { case issues, projects, chat, me }

    var body: some View {
        TabView(selection: $selection) {
            IssuesListView()
                .tabItem { SwiftUI.Label("Issues", systemImage: "square.stack") }
                .tag(Tab.issues)

            ProjectsView(onSelectProject: { selection = .issues })
                .tabItem { SwiftUI.Label("Projects", systemImage: "folder") }
                .tag(Tab.projects)

            ChatListView()
                .tabItem { SwiftUI.Label("Chat", systemImage: "bubble.left.and.bubble.right") }
                .tag(Tab.chat)

            MeView(user: user)
                .tabItem { SwiftUI.Label("Me", systemImage: "person.circle") }
                .tag(Tab.me)
        }
        .tint(Theme.textPrimary)
        .task {
            // Initial load shared across tabs.
            if store.data.tasks.isEmpty && store.data.projects.isEmpty {
                await store.data.loadInitial()
            }
        }
    }
}
