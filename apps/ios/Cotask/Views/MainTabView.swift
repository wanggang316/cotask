import SwiftUI

/// Authenticated shell: Inbox / Issues / Projects / Me, and Chat apart on
/// the right of the tab bar. Chat is not a tab: its button opens a sheet
/// that starts a new chat each time.
struct MainTabView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase
    let user: User

    @State private var selection: TabID = .inbox
    @State private var showChat = false
    private let push = PushNotifications.shared

    enum TabID: Hashable { case inbox, issues, projects, me, chat }

    /// The selection of the tab bar. Picking Chat opens the chat sheet and
    /// keeps the tab that was open.
    private var tabSelection: Binding<TabID> {
        Binding(
            get: { selection },
            set: { tab in
                if tab == .chat {
                    showChat = true
                } else {
                    selection = tab
                }
            }
        )
    }

    var body: some View {
        Group {
            if #available(iOS 18.0, *) {
                tabs
            } else {
                legacyTabs
            }
        }
        .tint(Theme.textPrimary)
        .sheet(isPresented: $showChat) {
            ChatSheet()
        }
        .task {
            // Initial load shared across tabs.
            if store.data.tasks.isEmpty && store.data.projects.isEmpty {
                await store.data.loadInitial()
            }
        }
        // Pushes: ask once, then register at each launch and send the token.
        .task { await push.register() }
        .task(id: push.deviceToken) {
            guard let token = push.deviceToken else { return }
            await store.registerDevice(token: token)
        }
        // A tap on a push opens its task, in its team.
        .task(id: push.pendingRoute) {
            guard let route = push.pendingRoute else { return }
            push.pendingRoute = nil
            await store.open(route)
        }
        .onChange(of: store.inbox.requestedTaskId) { _, id in
            if id != nil { selection = .inbox }
        }
        // A push while the app is open: the inbox reads itself again.
        .onChange(of: push.foregroundPushes) { _, _ in
            _Concurrency.Task { await store.inbox.load() }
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

    private func showIssues() {
        selection = .issues
    }

    private var projectsTab: some View {
        NavigationStack {
            ProjectsView(onSelectProject: showIssues)
        }
    }

    /// The tab bar from iOS 18: Chat takes the search role, which puts it
    /// apart on the right of the bar (a round button of its own from iOS 26).
    @available(iOS 18.0, *)
    private var tabs: some View {
        TabView(selection: tabSelection) {
            Tab(value: TabID.inbox) {
                InboxView()
            } label: {
                tabLabel("Inbox", icon: "tray", tab: .inbox)
            }
            .badge(store.inbox.unread)

            Tab(value: TabID.issues) {
                IssuesListView()
            } label: {
                tabLabel("Issues", icon: "checklist.rtl", filled: false, tab: .issues)
            }

            Tab(value: TabID.projects) {
                projectsTab
            } label: {
                tabLabel("Projects", icon: "square.stack", tab: .projects)
            }

            Tab(value: TabID.me) {
                MeView(user: user, onSelectProject: showIssues)
            } label: {
                tabLabel("Me", icon: "person.circle", tab: .me)
            }

            Tab(value: TabID.chat, role: .search) {
                Color.clear
            } label: {
                tabLabel("Chat", icon: "bubble.left.and.bubble.right", tab: .chat)
            }
        }
    }

    /// The tab bar on iOS 17: Chat is the last item of the bar.
    private var legacyTabs: some View {
        TabView(selection: tabSelection) {
            InboxView()
                .tabItem { tabLabel("Inbox", icon: "tray", tab: .inbox) }
                .badge(store.inbox.unread)
                .tag(TabID.inbox)

            IssuesListView()
                .tabItem { tabLabel("Issues", icon: "checklist.rtl", filled: false, tab: .issues) }
                .tag(TabID.issues)

            projectsTab
                .tabItem { tabLabel("Projects", icon: "square.stack", tab: .projects) }
                .tag(TabID.projects)

            MeView(user: user, onSelectProject: showIssues)
                .tabItem { tabLabel("Me", icon: "person.circle", tab: .me) }
                .tag(TabID.me)

            Color.clear
                .tabItem { tabLabel("Chat", icon: "bubble.left.and.bubble.right", tab: .chat) }
                .tag(TabID.chat)
        }
    }

    /// The label of a tab: an icon alone, no title under it. The outline
    /// symbol, and its filled form on the selected tab: the tab bar fills
    /// every symbol by default, so the variant is set by hand. The title
    /// stays as the accessibility label for VoiceOver.
    /// `filled: false` is for a symbol with no `.fill` form (checklist.rtl),
    /// which then looks the same selected or not, apart from the tint.
    private func tabLabel(_ title: String, icon: String, filled: Bool = true, tab: TabID) -> some View {
        Image(systemName: filled && selection == tab ? "\(icon).fill" : icon)
            .environment(\.symbolVariants, .none)
            .accessibilityLabel(Text(title))
    }
}
