import SwiftUI

/// Team gate inside the authenticated session. Shows the tab shell only when
/// a team is selected, so that no team-scoped request goes out without one.
struct TeamGateView: View {
    @Environment(AppStore.self) private var store
    let user: User

    var body: some View {
        Group {
            switch store.teamPhase {
            case .loading:
                LoadingView()
            case .failed(let message):
                TeamMessageView(
                    icon: "exclamationmark.triangle",
                    title: "Could not load your teams",
                    message: message
                )
            case .noTeam:
                TeamMessageView(
                    icon: "person.3",
                    title: "You are not in a team",
                    message: "Create a team on the web, or ask a team owner to add you. Then refresh."
                )
            case .picking:
                TeamPickerScreen()
            case .selected(let team):
                // A new identity per team resets navigation, filters and the
                // initial load of the tab shell.
                MainTabView(user: user)
                    .id(team.id)
            }
        }
        .task {
            if case .loading = store.teamPhase {
                await store.loadTeams()
            }
        }
    }
}

/// Full-screen message with refresh and sign-out actions.
private struct TeamMessageView: View {
    @Environment(AppStore.self) private var store
    let icon: String
    let title: String
    let message: String

    var body: some View {
        VStack(spacing: 16) {
            EmptyStateView(icon: icon, title: title, message: message)
            Button {
                _Concurrency.Task { await store.loadTeams() }
            } label: {
                HStack {
                    Image(systemName: "arrow.clockwise")
                    Text("Refresh")
                }
                .font(.headline)
                .frame(maxWidth: .infinity)
                .padding(.vertical, 14)
                .background(Theme.accent)
                .foregroundStyle(.white)
                .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
            }
            SignOutButton()
        }
        .padding(24)
        .frame(maxWidth: 480)
    }
}

/// First choice of a team after sign-in.
private struct TeamPickerScreen: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                ScrollView {
                    VStack(spacing: 20) {
                        Text("Select the team to work in. You can change it later in Me.")
                            .font(.subheadline)
                            .foregroundStyle(Theme.textSecondary)
                            .frame(maxWidth: .infinity, alignment: .leading)
                        TeamList { team in
                            _Concurrency.Task { await store.selectTeam(team) }
                        }
                        SignOutButton()
                    }
                    .padding(16)
                }
                .refreshable { await store.refreshTeams() }
            }
            .navigationTitle("Teams")
            .navigationBarTitleDisplayMode(.large)
            .toolbarBackground(Theme.surface, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
        }
    }
}

/// Sheet to change the team from the Me view.
struct TeamSwitcherSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                ScrollView {
                    TeamList { team in
                        dismiss()
                        _Concurrency.Task { await store.selectTeam(team) }
                    }
                    .padding(16)
                }
                .refreshable { await store.refreshTeams() }
            }
            .navigationTitle("Teams")
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(Theme.surface, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
            }
        }
        .task { await store.refreshTeams() }
    }
}

/// The teams of the user; the selected team has a checkmark.
private struct TeamList: View {
    @Environment(AppStore.self) private var store
    let onSelect: (Team) -> Void

    var body: some View {
        VStack(spacing: 0) {
            ForEach(Array(store.teams.enumerated()), id: \.element.id) { index, team in
                if index > 0 {
                    Divider().overlay(Theme.border).padding(.leading, 44)
                }
                Button {
                    onSelect(team)
                } label: {
                    row(team)
                }
                .buttonStyle(.plain)
            }
        }
        .panel()
    }

    private func row(_ team: Team) -> some View {
        HStack(spacing: 12) {
            Image(systemName: "person.3")
                .foregroundStyle(Theme.textSecondary)
                .frame(width: 20)
            VStack(alignment: .leading, spacing: 2) {
                Text(team.name)
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(Theme.textPrimary)
                Text(team.role.map { "\(team.slug) · \($0.title)" } ?? team.slug)
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
            Spacer()
            if store.currentTeam?.id == team.id {
                Image(systemName: "checkmark")
                    .foregroundStyle(Theme.accent)
            }
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 12)
        .contentShape(Rectangle())
    }
}

struct SignOutButton: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        Button(role: .destructive) {
            _Concurrency.Task { await store.logout() }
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
}
