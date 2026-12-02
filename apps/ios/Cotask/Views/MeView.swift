import SwiftUI

/// Account screen: the signed-in user, the team, a few team stats, and the
/// pages of the team. A system grouped list, like the Settings app.
struct MeView: View {
    @Environment(AppStore.self) private var store
    let user: User

    @State private var showingTeams = false

    private var data: TaskStore { store.data }

    var body: some View {
        NavigationStack {
            List {
                Section {
                    profileRow
                }
                Section {
                    teamRow
                }
                Section("Overview") {
                    statRow(title: "Issues", value: data.tasks.count, icon: "tray.full")
                    statRow(title: "Open", value: openCount, icon: "circle")
                    statRow(title: "Projects", value: data.projects.filter { !$0.isArchived }.count, icon: "folder")
                }
                Section {
                    NavigationLink {
                        AgentsView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Agents", icon: "cpu")
                    }
                    NavigationLink {
                        SkillsView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Skills", icon: "book.pages")
                    }
                    NavigationLink {
                        SchedulesView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Schedules", icon: "calendar.badge.clock")
                    }
                    NavigationLink {
                        SettingsView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Settings", icon: "gearshape")
                    }
                }
                .listRowBackground(Theme.groupedRow)
            }
            .groupedListStyle()
            .navigationTitle("Me")
            .navigationBarTitleDisplayMode(.large)
            .sheet(isPresented: $showingTeams) {
                TeamSwitcherSheet()
            }
        }
    }

    /// The person: a tap opens the account page with the email and sign out.
    private var profileRow: some View {
        NavigationLink {
            ProfileView(user: user).hidesTabBar()
        } label: {
            HStack(spacing: 14) {
                UserAvatar(name: displayName, avatarUrl: user.avatarUrl, size: 56)
                VStack(alignment: .leading, spacing: 2) {
                    Text(displayName)
                        .font(.title3.weight(.semibold))
                        .foregroundStyle(Theme.textPrimary)
                        .lineLimit(1)
                    Text(user.email)
                        .font(.subheadline)
                        .foregroundStyle(Theme.textSecondary)
                        .lineLimit(1)
                }
            }
            .padding(.vertical, 4)
        }
        .listRowBackground(Theme.groupedRow)
    }

    private var teamRow: some View {
        Button {
            showingTeams = true
        } label: {
            HStack {
                MenuRowLabel(title: "Team", icon: "person.3")
                Spacer()
                Text(store.currentTeam?.name ?? "—")
                    .foregroundStyle(Theme.textSecondary)
                    .lineLimit(1)
                Image(systemName: "chevron.right")
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(Color(uiColor: .tertiaryLabel))
            }
            .contentShape(Rectangle())
        }
        .foregroundStyle(Theme.textPrimary)
        .listRowBackground(Theme.groupedRow)
    }

    private func statRow(title: String, value: Int, icon: String) -> some View {
        LabeledContent {
            Text("\(value)")
                .monospacedDigit()
                .foregroundStyle(Theme.textSecondary)
        } label: {
            MenuRowLabel(title: title, icon: icon)
        }
        .listRowBackground(Theme.groupedRow)
    }

    private var displayName: String { user.name.isEmpty ? user.email : user.name }

    private var openCount: Int {
        data.tasks.filter { !$0.status.isTerminal }.count
    }
}

/// The label of a row of a grouped list: an icon in the accent colour and the
/// title in the body font, as in the Settings app.
struct MenuRowLabel: View {
    let title: String
    let icon: String

    var body: some View {
        SwiftUI.Label {
            Text(title)
                .foregroundStyle(Theme.textPrimary)
        } icon: {
            Image(systemName: icon)
                .foregroundStyle(Theme.accent)
        }
    }
}

/// The account of the person: the email, the day they joined, and sign out.
struct ProfileView: View {
    let user: User
    @State private var confirmingSignOut = false
    @Environment(AppStore.self) private var store

    var body: some View {
        List {
            Section {
                VStack(spacing: 10) {
                    UserAvatar(name: displayName, avatarUrl: user.avatarUrl, size: 84)
                    Text(displayName)
                        .font(.title2.weight(.semibold))
                        .foregroundStyle(Theme.textPrimary)
                        .multilineTextAlignment(.center)
                }
                .frame(maxWidth: .infinity)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
            }
            Section {
                LabeledContent {
                    Text(user.email)
                        .lineLimit(1)
                        .truncationMode(.middle)
                } label: {
                    MenuRowLabel(title: "Email", icon: "envelope")
                }
                LabeledContent {
                    Text(DateFormatting.shortDate(from: user.createdAt) ?? "—")
                } label: {
                    MenuRowLabel(title: "Joined", icon: "calendar")
                }
            }
            .listRowBackground(Theme.groupedRow)
            Section {
                Button("Sign out", role: .destructive) {
                    confirmingSignOut = true
                }
                .frame(maxWidth: .infinity)
                .foregroundStyle(Theme.danger)
            }
            .listRowBackground(Theme.groupedRow)
        }
        .groupedListStyle()
        .navigationTitle("Account")
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog("Sign out of Cotask?", isPresented: $confirmingSignOut, titleVisibility: .visible) {
            Button("Sign out", role: .destructive) {
                _Concurrency.Task { await store.logout() }
            }
        }
    }

    private var displayName: String { user.name.isEmpty ? user.email : user.name }
}
