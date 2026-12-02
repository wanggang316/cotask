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
                .tabItem { tabLabel("Issues", icon: "list.bullet.clipboard", tab: .issues) }
                .tag(Tab.issues)

            ProjectsView(onSelectProject: { selection = .issues })
                .tabItem { tabLabel("Projects", icon: "square.stack", tab: .projects) }
                .tag(Tab.projects)

            ChatListView()
                .tabItem { tabLabel("Chat", icon: "bubble.left.and.bubble.right", tab: .chat) }
                .tag(Tab.chat)

            MeView(user: user)
                .tabItem { tabLabel("Me", icon: "person.circle", tab: .me) }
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

    /// The label of a tab: the outline symbol, and its filled form on the
    /// selected tab. The tab bar fills every symbol by default, so the
    /// variant is set by hand.
    private func tabLabel(_ title: String, icon: String, tab: Tab) -> some View {
        SwiftUI.Label {
            Text(title)
        } icon: {
            Image(systemName: selection == tab ? "\(icon).fill" : icon)
                .environment(\.symbolVariants, .none)
        }
    }
}
