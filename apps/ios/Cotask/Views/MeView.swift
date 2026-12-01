import SwiftUI

/// Account screen: shows the signed-in user, the team, a few team stats, and logout.
struct MeView: View {
    @Environment(AppStore.self) private var store
    let user: User

    @State private var showingTeams = false

    private var data: TaskStore { store.data }

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                ScrollView {
                    VStack(spacing: 20) {
                        profileHeader
                        teamRow
                        statsGrid
                        workspaceLinks
                    }
                    .padding(16)
                }
            }
            .navigationTitle("Me")
            .navigationBarTitleDisplayMode(.large)
            .sheet(isPresented: $showingTeams) {
                TeamSwitcherSheet()
            }
        }
    }

    private var teamRow: some View {
        Button {
            showingTeams = true
        } label: {
            HStack(spacing: 12) {
                Image(systemName: "person.3")
                    .foregroundStyle(Theme.textSecondary)
                    .frame(width: 20)
                Text("Team")
                    .font(.subheadline)
                    .foregroundStyle(Theme.textSecondary)
                Spacer()
                Text(store.currentTeam?.name ?? "—")
                    .font(.subheadline)
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1)
                Image(systemName: "chevron.right")
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 14)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .panel()
    }

    /// The pages of the team beyond the issues: agents, skills, schedules and settings.
    private var workspaceLinks: some View {
        VStack(spacing: 0) {
            NavigationLink {
                AgentsView().hidesTabBar()
            } label: {
                linkRow(icon: "cpu", title: "Agents")
            }
            Divider().overlay(Theme.border).padding(.leading, 44)
            NavigationLink {
                SkillsView().hidesTabBar()
            } label: {
                linkRow(icon: "book.pages", title: "Skills")
            }
            Divider().overlay(Theme.border).padding(.leading, 44)
            NavigationLink {
                SchedulesView().hidesTabBar()
            } label: {
                linkRow(icon: "calendar.badge.clock", title: "Schedules")
            }
            Divider().overlay(Theme.border).padding(.leading, 44)
            NavigationLink {
                SettingsView().hidesTabBar()
            } label: {
                linkRow(icon: "gearshape", title: "Settings")
            }
        }
        .panel()
    }

    private func linkRow(icon: String, title: String) -> some View {
        HStack(spacing: 12) {
            Image(systemName: icon)
                .foregroundStyle(Theme.accent)
                .frame(width: 20)
            Text(title)
                .font(.subheadline)
                .foregroundStyle(Theme.textPrimary)
            Spacer()
            Image(systemName: "chevron.right")
                .font(.caption)
                .foregroundStyle(Theme.textSecondary)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 12)
        .contentShape(Rectangle())
    }

    /// The person: a tap opens the account page with the email and sign out.
    private var profileHeader: some View {
        NavigationLink {
            ProfileView(user: user).hidesTabBar()
        } label: {
            HStack(spacing: 14) {
                UserAvatar(name: user.name.isEmpty ? user.email : user.name, avatarUrl: user.avatarUrl, size: 56)
                VStack(alignment: .leading, spacing: 3) {
                    Text(user.name.isEmpty ? user.email : user.name)
                        .font(.title3.bold())
                        .foregroundStyle(Theme.textPrimary)
                        .lineLimit(1)
                    Text(user.email)
                        .font(.subheadline)
                        .foregroundStyle(Theme.textSecondary)
                        .lineLimit(1)
                }
                Spacer()
                Image(systemName: "chevron.right")
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
            .padding(14)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .panel()
    }

    private var statsGrid: some View {
        HStack(spacing: 12) {
            statCard(title: "Issues", value: "\(data.tasks.count)", icon: "tray.full")
            statCard(title: "Open", value: "\(openCount)", icon: "circle")
            statCard(title: "Projects", value: "\(data.projects.filter { !$0.isArchived }.count)", icon: "folder")
        }
    }

    private func statCard(title: String, value: String, icon: String) -> some View {
        VStack(spacing: 6) {
            Image(systemName: icon)
                .font(.system(size: 18))
                .foregroundStyle(Theme.accent)
            Text(value)
                .font(.title3.bold())
                .foregroundStyle(Theme.textPrimary)
            Text(title)
                .font(.caption)
                .foregroundStyle(Theme.textSecondary)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 16)
        .panel()
    }

    private var openCount: Int {
        data.tasks.filter { !$0.status.isTerminal }.count
    }
}

/// The account of the person: the email, the day they joined, and sign out.
struct ProfileView: View {
    let user: User
    @State private var confirmingSignOut = false
    @Environment(AppStore.self) private var store

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()
            ScrollView {
                VStack(spacing: 20) {
                    VStack(spacing: 12) {
                        UserAvatar(name: user.name.isEmpty ? user.email : user.name, avatarUrl: user.avatarUrl, size: 84)
                        Text(user.name.isEmpty ? user.email : user.name)
                            .font(.title2.bold())
                            .foregroundStyle(Theme.textPrimary)
                    }
                    .padding(.top, 8)

                    VStack(spacing: 0) {
                        infoRow(icon: "envelope", label: "Email", value: user.email)
                        Divider().overlay(Theme.border).padding(.leading, 44)
                        infoRow(icon: "calendar", label: "Joined",
                                value: DateFormatting.shortDate(from: user.createdAt) ?? "—")
                    }
                    .panel()

                    Button(role: .destructive) {
                        confirmingSignOut = true
                    } label: {
                        HStack {
                            Image(systemName: "rectangle.portrait.and.arrow.right")
                            Text("Sign out")
                        }
                        .font(.headline)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 14)
                        .background(Theme.panel)
                        .foregroundStyle(Theme.warmAccent)
                        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                        .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Theme.border))
                    }
                }
                .padding(16)
            }
        }
        .navigationTitle("Account")
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog("Sign out of Cotask?", isPresented: $confirmingSignOut, titleVisibility: .visible) {
            Button("Sign out", role: .destructive) {
                _Concurrency.Task { await store.logout() }
            }
        }
    }

    private func infoRow(icon: String, label: String, value: String) -> some View {
        HStack(spacing: 12) {
            Image(systemName: icon)
                .foregroundStyle(Theme.textSecondary)
                .frame(width: 20)
            Text(label)
                .font(.subheadline)
                .foregroundStyle(Theme.textSecondary)
            Spacer()
            Text(value)
                .font(.subheadline)
                .foregroundStyle(Theme.textPrimary)
                .lineLimit(1)
                .truncationMode(.middle)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 14)
    }
}
