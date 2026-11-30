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
                        VStack(spacing: 0) {
                            infoRow(icon: "envelope", label: "Email", value: user.email)
                            Divider().overlay(Theme.border).padding(.leading, 44)
                            infoRow(icon: "calendar", label: "Joined",
                                    value: DateFormatting.shortDate(from: user.createdAt) ?? "—")
                            Divider().overlay(Theme.border).padding(.leading, 44)
                            infoRow(icon: "link", label: "Backend", value: apiBaseURL)
                        }
                        .panel()

                        SignOutButton()
                    }
                    .padding(16)
                }
            }
            .navigationTitle("Me")
            .navigationBarTitleDisplayMode(.large)
            .toolbarBackground(Theme.surface, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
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
                AgentsView()
            } label: {
                linkRow(icon: "cpu", title: "Agents")
            }
            Divider().overlay(Theme.border).padding(.leading, 44)
            NavigationLink {
                SkillsView()
            } label: {
                linkRow(icon: "book.pages", title: "Skills")
            }
            Divider().overlay(Theme.border).padding(.leading, 44)
            NavigationLink {
                SchedulesView()
            } label: {
                linkRow(icon: "calendar.badge.clock", title: "Schedules")
            }
            Divider().overlay(Theme.border).padding(.leading, 44)
            NavigationLink {
                SettingsView()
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

    private var profileHeader: some View {
        VStack(spacing: 12) {
            ZStack {
                Circle().fill(Theme.accent.opacity(0.2)).frame(width: 76, height: 76)
                Text(initials)
                    .font(.title.bold())
                    .foregroundStyle(Theme.accent)
            }
            Text(user.name.isEmpty ? user.email : user.name)
                .font(.title2.bold())
                .foregroundStyle(Theme.textPrimary)
            Text(user.email)
                .font(.subheadline)
                .foregroundStyle(Theme.textSecondary)
        }
        .padding(.top, 8)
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

    private var openCount: Int {
        data.tasks.filter { !$0.status.isTerminal }.count
    }

    private var initials: String {
        let source = user.name.isEmpty ? user.email : user.name
        let parts = source.split(separator: " ")
        if parts.count >= 2 {
            return String(parts[0].prefix(1) + parts[1].prefix(1)).uppercased()
        }
        return String(source.prefix(2)).uppercased()
    }
}
