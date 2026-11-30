import SwiftUI

/// Authenticated shell: Inbox / Projects / Chat / Me.
struct MainTabView: View {
    @Environment(AppStore.self) private var store
    let user: User

    @State private var selection: Tab = .inbox

    enum Tab: Hashable { case inbox, projects, chat, me }

    var body: some View {
        TabView(selection: $selection) {
            IssuesListView()
                .tabItem { SwiftUI.Label("Inbox", systemImage: "tray.full") }
                .tag(Tab.inbox)

            ProjectsView(onSelectProject: { selection = .inbox })
                .tabItem { SwiftUI.Label("Projects", systemImage: "folder") }
                .tag(Tab.projects)

            ChatListView()
                .tabItem { SwiftUI.Label("Chat", systemImage: "bubble.left.and.bubble.right") }
                .tag(Tab.chat)

            MeView(user: user)
                .tabItem { SwiftUI.Label("Me", systemImage: "person.circle") }
                .tag(Tab.me)
        }
        .tint(Theme.accent)
        .task {
            // Initial load shared across tabs.
            if store.data.tasks.isEmpty && store.data.projects.isEmpty {
                await store.data.loadInitial()
            }
        }
    }
}
