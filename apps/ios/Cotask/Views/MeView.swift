import SwiftUI

/// The personal centre, like the Settings app: the person on top (a large
/// avatar, the name, the team and the email), then the teams to switch
/// between, the pages of the person, the pages of the team, and resetting
/// the preferences, as the sections of Settings on the web. Each row has a
/// coloured icon tile.
struct MeView: View {
    @Environment(AppStore.self) private var store
    let user: User
    let onSelectProject: () -> Void
    @State private var confirmingReset = false
    @State private var resetError: String?

    var body: some View {
        NavigationStack {
            List {
                Section {
                    header
                        .listRowBackground(Color.clear)
                        .listRowSeparator(.hidden)
                        .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 4, trailing: 16))
                }
                if !store.teams.isEmpty {
                    GroupSection {
                        ForEach(store.teams) { team in
                            teamRow(team)
                        }
                    } header: {
                        Text("Teams")
                    }
                }
                // As the groups of Settings on the web: the person, the team,
                // and resetting the preferences.
                GroupSection {
                    NavigationLink {
                        ProfileView(user: user).hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Account", icon: "person.crop.circle", tint: Theme.accent)
                    }
                    NavigationLink {
                        AppearanceSettingsView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Appearance", icon: "circle.lefthalf.filled", tint: Color(hex: "#AF52DE"))
                    }
                    NavigationLink {
                        NotificationsSettingsView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Notifications", icon: "bell.badge", tint: Color(hex: "#FF3B30"))
                    }
                    NavigationLink {
                        ChatSettingsView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Chat", icon: "bubble.left.and.bubble.right", tint: Color(hex: "#00C7BE"))
                    }
                }
                GroupSection {
                    NavigationLink {
                        TeamSettingsView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Members", icon: "person.2", tint: Color(hex: "#0A84FF"))
                    }
                    NavigationLink {
                        ProjectsView(onSelectProject: onSelectProject).hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Projects", icon: "square.stack", tint: Theme.accent)
                    }
                    NavigationLink {
                        AgentsView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Agents", icon: "cpu", tint: Color(hex: "#5E5CE6"))
                    }
                    NavigationLink {
                        SkillsView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Skills", icon: "book.pages", tint: Theme.warmAccent)
                    }
                    NavigationLink {
                        LabelsSettingsView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Labels", icon: "tag", tint: Color(hex: "#FF2D55"))
                    }
                    NavigationLink {
                        IntegrationsView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Integrations", icon: "puzzlepiece.extension", tint: Color(hex: "#8E8E93"))
                    }
                    NavigationLink {
                        SchedulesView().hidesTabBar()
                    } label: {
                        MenuRowLabel(title: "Schedules", icon: "calendar.badge.clock", tint: Theme.success)
                    }
                } header: {
                    Text(store.currentTeam?.name ?? "Team")
                }
                GroupSection {
                    Button("Reset preferences", role: .destructive) {
                        confirmingReset = true
                    }
                    .frame(maxWidth: .infinity)
                    .foregroundStyle(Theme.danger)
                } footer: {
                    Text("Notifications and chat go back to their defaults. Your profile and appearance are kept.")
                }
            }
            .groupedListStyle()
            .navigationTitle("Me")
            // The large avatar is the title of the page.
            .toolbar(.hidden, for: .navigationBar)
            .refreshable { await store.refreshTeams() }
            .confirmationDialog("Reset preferences?", isPresented: $confirmingReset, titleVisibility: .visible) {
                Button("Reset", role: .destructive) { resetPreferences() }
            } message: {
                Text("Notification and chat preferences go back to their defaults.")
            }
            .alert("Could not reset", isPresented: Binding(get: { resetError != nil }, set: { if !$0 { resetError = nil } })) {
                Button("OK", role: .cancel) {}
            } message: {
                Text(resetError ?? "")
            }
        }
    }

    private func resetPreferences() {
        _Concurrency.Task {
            do {
                _ = try await APIClient.shared.resetPreferences()
            } catch {
                resetError = message(error)
            }
        }
    }

    /// The person, centred: the avatar, the name, and the team and email.
    private var header: some View {
        VStack(spacing: 6) {
            UserAvatar(name: displayName, avatarUrl: user.avatarUrl, size: 96)
                .padding(.bottom, 6)
            Text(displayName)
                .font(.title.weight(.bold))
                .foregroundStyle(Theme.textPrimary)
                .lineLimit(1)
            Text([store.currentTeam?.name, user.email].compactMap { $0 }.joined(separator: " · "))
                .font(.subheadline)
                .foregroundStyle(Theme.textSecondary)
                .lineLimit(1)
                .truncationMode(.middle)
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 24)
    }

    /// A team; a tap switches to it, and the current team has a checkmark.
    private func teamRow(_ team: Team) -> some View {
        Button {
            guard store.currentTeam?.id != team.id else { return }
            _Concurrency.Task { await store.selectTeam(team) }
        } label: {
            HStack(spacing: 12) {
                IconTile(icon: "person.3.fill", tint: Color(hex: "#30B0C7"))
                VStack(alignment: .leading, spacing: 1) {
                    Text(team.name)
                        .foregroundStyle(Theme.textPrimary)
                    if let role = team.role {
                        Text(role.title)
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                    }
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
        .buttonStyle(.plain)
    }

    private var displayName: String { user.name.isEmpty ? user.email : user.name }
}

/// A white symbol on a rounded square of colour, as the icons of the rows of
/// the Settings app.
struct IconTile: View {
    let icon: String
    let tint: Color
    var size: CGFloat = 30

    var body: some View {
        Image(systemName: icon)
            .font(.system(size: size * 0.5, weight: .medium))
            .foregroundStyle(.white)
            .frame(width: size, height: size)
            .background(tint, in: RoundedRectangle(cornerRadius: size * 0.24, style: .continuous))
    }
}

/// The label of a row of a grouped list: a coloured icon tile and the title in
/// the body font, as in the Settings app.
struct MenuRowLabel: View {
    let title: String
    let icon: String
    var tint: Color = Theme.accent

    var body: some View {
        HStack(spacing: 12) {
            IconTile(icon: icon, tint: tint)
            Text(title)
                .foregroundStyle(Theme.textPrimary)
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
                .listRowSeparator(.hidden)
                .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
            }
            if let errorMessage {
                ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
            }
            GroupSection {
                TextField("Display name", text: $displayName)
                TextField("About you", text: $profileDescription, axis: .vertical)
                    .lineLimit(2...6)
            } header: {
                Text("Profile")
            } footer: {
                Text("Agents see your name and what you wrote about you.")
            }
            GroupSection {
                LabeledContent {
                    Text(DateFormatting.shortDate(from: user.createdAt) ?? "—")
                } label: {
                    MenuRowLabel(title: "Joined", icon: "calendar", tint: Color(hex: "#8E8E93"))
                }
            }
            GroupSection {
                Button("Sign out", role: .destructive) {
                    confirmingSignOut = true
                }
                .frame(maxWidth: .infinity)
                .foregroundStyle(Theme.danger)
            }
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
        // With no display name of their own, the person is shown by their name.
        savedName = (s.displayName?.isEmpty == false ? s.displayName : nil) ?? current.name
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
