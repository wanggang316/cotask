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
            List {
                Section {
                    TeamRows { team in
                        _Concurrency.Task { await store.selectTeam(team) }
                    }
                } footer: {
                    Text("Select the team to work in. You can change it later in Me.")
                }
                .listRowBackground(Theme.groupedRow)
                Section {
                    Button("Sign out", role: .destructive) {
                        _Concurrency.Task { await store.logout() }
                    }
                    .frame(maxWidth: .infinity)
                    .foregroundStyle(Theme.danger)
                }
                .listRowBackground(Theme.groupedRow)
            }
            .groupedListStyle()
            .refreshable { await store.refreshTeams() }
            .navigationTitle("Teams")
            .navigationBarTitleDisplayMode(.large)
        }
    }
}

/// Sheet to change the team from the Me view.
struct TeamSwitcherSheet: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            List {
                Section {
                    TeamRows { team in
                        dismiss()
                        _Concurrency.Task { await store.selectTeam(team) }
                    }
                }
                .listRowBackground(Theme.groupedRow)
            }
            .groupedListStyle()
            .refreshable { await store.refreshTeams() }
            .navigationTitle("Teams")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
            }
        }
        .task { await store.refreshTeams() }
    }
}

/// The teams of the user, as rows of a list; the selected team has a checkmark.
private struct TeamRows: View {
    @Environment(AppStore.self) private var store
    let onSelect: (Team) -> Void

    var body: some View {
        ForEach(store.teams) { team in
            Button {
                onSelect(team)
            } label: {
                HStack(spacing: 12) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(team.name)
                            .foregroundStyle(Theme.textPrimary)
                        Text(team.role.map { "\(team.slug) · \($0.title)" } ?? team.slug)
                            .font(.subheadline)
                            .foregroundStyle(Theme.textSecondary)
                    }
                    Spacer()
                    if store.currentTeam?.id == team.id {
                        Image(systemName: "checkmark")
                            .fontWeight(.semibold)
                            .foregroundStyle(Theme.accent)
                    }
                }
                .contentShape(Rectangle())
            }
        }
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
            .foregroundStyle(Theme.danger)
            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Theme.border))
        }
    }
}
