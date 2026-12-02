import SwiftUI

/// Account screen: the signed-in user, the team, and the pages of the team.
/// A system grouped list, like the Settings app.
struct MeView: View {
    @Environment(AppStore.self) private var store
    let user: User

    @State private var showingTeams = false

    var body: some View {
        NavigationStack {
            List {
                Section {
                    profileRow
                }
                Section {
                    teamRow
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

    private var displayName: String { user.name.isEmpty ? user.email : user.name }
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

/// The account of the person: the profile that agents see (name and about
/// you), the email, the day they joined, and sign out.
struct ProfileView: View {
    let user: User
    @Environment(AppStore.self) private var store
    @State private var confirmingSignOut = false
    @State private var displayName = ""
    @State private var profileDescription = ""
    @State private var savedName = ""
    @State private var savedDescription = ""
    @State private var saving = false
    @State private var errorMessage: String?

    private let api = APIClient.shared

    var body: some View {
        List {
            Section {
                VStack(spacing: 10) {
                    UserAvatar(name: shownName, avatarUrl: user.avatarUrl, size: 84)
                    Text(shownName)
                        .font(.title2.weight(.semibold))
                        .foregroundStyle(Theme.textPrimary)
                        .multilineTextAlignment(.center)
                    Text(user.email)
                        .font(.subheadline)
                        .foregroundStyle(Theme.textSecondary)
                }
                .frame(maxWidth: .infinity)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
            }
            if let errorMessage {
                ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
            }
            Section {
                TextField("Display name", text: $displayName)
                TextField("About you", text: $profileDescription, axis: .vertical)
                    .lineLimit(2...6)
            } header: {
                Text("Profile")
            } footer: {
                Text("Agents see your name and what you wrote about you.")
            }
            .listRowBackground(Theme.groupedRow)
            Section {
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
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                if saving {
                    ProgressView()
                } else {
                    Button("Save") { save() }
                        .fontWeight(.semibold)
                        .disabled(!changed)
                }
            }
        }
        .task { await load() }
        .confirmationDialog("Sign out of Cotask?", isPresented: $confirmingSignOut, titleVisibility: .visible) {
            Button("Sign out", role: .destructive) {
                _Concurrency.Task { await store.logout() }
            }
        }
    }

    /// The user as the app knows it now: the name changes after a save.
    private var current: User {
        if case .authenticated(let u) = store.phase { return u }
        return user
    }

    private var shownName: String { current.name.isEmpty ? current.email : current.name }

    private var changed: Bool {
        displayName != savedName || profileDescription != savedDescription
    }

    private func load() async {
        guard let s = try? await api.settings() else { return }
        savedName = s.displayName ?? ""
        savedDescription = s.profileDescription ?? ""
        displayName = savedName
        profileDescription = savedDescription
    }

    private func save() {
        saving = true
        _Concurrency.Task {
            do {
                let s = try await api.updateProfile(displayName: displayName, profileDescription: profileDescription)
                savedName = s.displayName ?? displayName
                savedDescription = s.profileDescription ?? profileDescription
                displayName = savedName
                profileDescription = savedDescription
                await store.refreshUser()
            } catch {
                errorMessage = message(error)
            }
            saving = false
        }
    }
}
