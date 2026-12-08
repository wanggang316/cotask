import SwiftUI

/// Authenticated shell: Inbox / Issues / Projects / Chat / Me.
struct MainTabView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase
    let user: User

    @State private var selection: Tab = .inbox

    enum Tab: Hashable { case inbox, issues, projects, chat, me }

    var body: some View {
        TabView(selection: $selection) {
            InboxView()
                .tabItem { tabLabel("Inbox", icon: "tray", tab: .inbox) }
                .badge(store.inbox.unread)
                .tag(Tab.inbox)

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
        // The badge of the inbox stays current on the other tabs too.
        .task(id: scenePhase) {
            guard scenePhase == .active else { return }
            while !_Concurrency.Task.isCancelled {
                await store.inbox.refreshCount()
                try? await _Concurrency.Task.sleep(for: .seconds(60))
            }
        }
    }

    /// The label of a tab: an icon alone, no title under it. The outline
    /// symbol, and its filled form on the selected tab: the tab bar fills
    /// every symbol by default, so the variant is set by hand. The title
    /// stays as the accessibility label for VoiceOver.
    private func tabLabel(_ title: String, icon: String, tab: Tab) -> some View {
        Image(systemName: selection == tab ? "\(icon).fill" : icon)
            .environment(\.symbolVariants, .none)
            .accessibilityLabel(Text(title))
    }
}
