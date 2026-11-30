import SwiftUI

// MARK: - Models

struct Member: Decodable, Hashable, Identifiable {
    let teamId: String
    let userId: String
    let email: String
    let name: String
    let role: TeamRole
    var id: String { userId }
}

/// A link that lets a person join a team. The code is its secret.
struct JoinLink: Decodable, Hashable, Identifiable {
    let id: String
    let code: String
    /// "admin" or "member".
    let role: String
    let expiresAt: String?
    let maxUses: Int?
    let useCount: Int
    let disabledAt: String?
    let createdAt: String

    var url: String { "\(serverAddress)/join/\(code)" }

    var isUsable: Bool {
        if disabledAt != nil { return false }
        if let maxUses, useCount >= maxUses { return false }
        if let expiresAt, let d = DateFormatting.date(from: expiresAt), d < Date() { return false }
        return true
    }
}

struct UserSettings: Decodable {
    let displayName: String?
    let profileDescription: String?
}

struct GitHubInstallation: Decodable, Hashable, Identifiable {
    let id: Int
    let account: String
    let allRepos: Bool
    let suspended: Bool
    let repos: [String]?
    let manageUrl: String
}

/// How the server is connected to GitHub. appSlug is "" without a GitHub App.
struct GitHubConnection: Decodable {
    let appSlug: String
    let installUrl: String
    let webhook: Bool
    let installations: [GitHubInstallation]?
}

struct LarkBinding: Decodable, Hashable, Identifiable {
    let id: String
    let name: String?
    let appId: String
    /// "feishu" or "lark".
    let region: String
    let agentId: String?
    /// "active" or "revoked".
    let status: String
}

private struct JoinLinkRequest: Encodable {
    let role: String
    let expiresAt: String?
    let maxUses: Int?
}

extension APIClient {
    func settings() async throws -> UserSettings {
        try await send(.GET, "/settings", as: UserSettings.self)
    }

    func updateProfile(displayName: String, profileDescription: String) async throws -> UserSettings {
        try await send(
            .PATCH, "/settings",
            body: ["displayName": displayName, "profileDescription": profileDescription], as: UserSettings.self
        )
    }

    func members(teamId: String) async throws -> [Member] {
        try await send(.GET, "/teams/\(teamId)/members", as: [Member].self)
    }

    func setRole(teamId: String, userId: String, role: TeamRole) async throws -> Member {
        try await send(.PATCH, "/teams/\(teamId)/members/\(userId)", body: ["role": role.rawValue], as: Member.self)
    }

    func removeMember(teamId: String, userId: String) async throws {
        try await sendNoContent(.DELETE, "/teams/\(teamId)/members/\(userId)")
    }

    func leaveTeam(teamId: String) async throws {
        try await sendNoContent(.POST, "/teams/\(teamId)/leave")
    }

    func joinLinks(teamId: String) async throws -> [JoinLink] {
        try await send(.GET, "/teams/\(teamId)/join-links", as: [JoinLink].self)
    }

    func createJoinLink(teamId: String, role: String, expiresAt: String?, maxUses: Int?) async throws -> JoinLink {
        try await send(
            .POST, "/teams/\(teamId)/join-links",
            body: JoinLinkRequest(role: role, expiresAt: expiresAt, maxUses: maxUses), as: JoinLink.self
        )
    }

    func disableJoinLink(teamId: String, linkId: String) async throws -> JoinLink {
        try await send(.POST, "/teams/\(teamId)/join-links/\(linkId)/disable", as: JoinLink.self)
    }

    func github() async throws -> GitHubConnection {
        try await send(.GET, "/github", as: GitHubConnection.self)
    }

    func larkBindings() async throws -> [LarkBinding] {
        try await send(.GET, "/integrations/lark/bindings", as: [LarkBinding].self)
    }

    func deleteLarkBinding(id: String) async throws {
        try await sendNoContent(.DELETE, "/integrations/lark/bindings/\(id)")
    }
}

// MARK: - Settings

/// The settings of the user and of the team: profile, members, join links and
/// integrations.
struct SettingsView: View {
    @Environment(AppStore.self) private var app
    @Environment(\.openURL) private var openURL

    @State private var displayName = ""
    @State private var profileDescription = ""
    @State private var profileSaved = false
    @State private var members: [Member] = []
    @State private var links: [JoinLink] = []
    @State private var github: GitHubConnection?
    @State private var lark: [LarkBinding] = []
    @State private var errorMessage: String?
    @State private var creatingLink = false
    @State private var confirmingLeave = false
    @State private var removing: Member?
    @AppStorage(Appearance.storageKey) private var appearance = Appearance.dark

    private let api = APIClient.shared
    private var team: Team? { app.currentTeam }
    private var meId: String? {
        if case .authenticated(let user) = app.phase { return user.id }
        return nil
    }

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()
            List {
                if let errorMessage {
                    ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                }
                profileSection
                appearanceSection
                membersSection
                if app.canManageTeam { joinLinksSection }
                githubSection
                if !lark.isEmpty { larkSection }
                Section {
                    Button("Leave \(team?.name ?? "the team")", role: .destructive) { confirmingLeave = true }
                }
                .listRowBackground(Theme.panel)
            }
            .scrollContentBackground(.hidden)
        }
        .navigationTitle("Settings")
        .navigationBarTitleDisplayMode(.inline)
        .toolbarBackground(Theme.surface, for: .navigationBar)
        .toolbarBackground(.visible, for: .navigationBar)
        .task { await load() }
        .refreshable { await load() }
        .sheet(isPresented: $creatingLink) {
            NewJoinLinkSheet { role, days, maxUses in
                guard let team else { return }
                let expires = days.map {
                    ISO8601DateFormatter().string(from: Date().addingTimeInterval(Double($0) * 86_400))
                }
                await act {
                    let link = try await api.createJoinLink(teamId: team.id, role: role, expiresAt: expires, maxUses: maxUses)
                    links.insert(link, at: 0)
                    UIPasteboard.general.string = link.url
                }
            }
        }
        .confirmationDialog("Leave this team?", isPresented: $confirmingLeave, titleVisibility: .visible) {
            Button("Leave", role: .destructive) {
                guard let team else { return }
                _Concurrency.Task {
                    await act { try await api.leaveTeam(teamId: team.id) }
                    if errorMessage == nil { await app.loadTeams() }
                }
            }
        } message: {
            Text("You lose access to its issues, projects and agents.")
        }
        .confirmationDialog(
            "Remove \(removing?.name ?? "")?",
            isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
            titleVisibility: .visible
        ) {
            Button("Remove", role: .destructive) {
                guard let team, let member = removing else { return }
                _Concurrency.Task {
                    await act { try await api.removeMember(teamId: team.id, userId: member.userId) }
                    await load()
                }
            }
        }
    }

    // MARK: Sections

    private var profileSection: some View {
        Section {
            TextField("Display name", text: $displayName)
            TextField("About you", text: $profileDescription, axis: .vertical)
                .lineLimit(2...5)
            Button(profileSaved ? "Saved" : "Save profile") {
                _Concurrency.Task {
                    await act {
                        _ = try await api.updateProfile(displayName: displayName, profileDescription: profileDescription)
                        profileSaved = true
                    }
                }
            }
            .disabled(profileSaved)
        } header: {
            Text("Profile")
        } footer: {
            Text("Agents see your name and what you wrote about you.")
        }
        .onChange(of: displayName) { _, _ in profileSaved = false }
        .onChange(of: profileDescription) { _, _ in profileSaved = false }
        .listRowBackground(Theme.panel)
    }

    private var membersSection: some View {
        Section("Members of \(team?.name ?? "the team")") {
            ForEach(members) { member in
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(member.name + (member.userId == meId ? " (you)" : ""))
                            .font(.callout)
                            .foregroundStyle(Theme.textPrimary)
                        Text(member.email)
                            .font(.caption)
                            .foregroundStyle(Theme.textSecondary)
                    }
                    Spacer()
                    if app.canManageTeam && member.userId != meId && member.role != .owner {
                        Menu {
                            ForEach([TeamRole.admin, .member], id: \.self) { role in
                                Button {
                                    guard let team else { return }
                                    _Concurrency.Task {
                                        await act { _ = try await api.setRole(teamId: team.id, userId: member.userId, role: role) }
                                        await load()
                                    }
                                } label: {
                                    if member.role == role {
                                        SwiftUI.Label(role.title, systemImage: "checkmark")
                                    } else {
                                        Text(role.title)
                                    }
                                }
                            }
                            Divider()
                            Button("Remove from the team", role: .destructive) { removing = member }
                        } label: {
                            HStack(spacing: 3) {
                                Text(member.role.title)
                                Image(systemName: "chevron.up.chevron.down").font(.caption2)
                            }
                            .font(.caption)
                        }
                    } else {
                        Text(member.role.title)
                            .font(.caption)
                            .foregroundStyle(Theme.textSecondary)
                    }
                }
            }
        }
        .listRowBackground(Theme.panel)
    }

    private var joinLinksSection: some View {
        Section {
            ForEach(links) { link in
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        Text(link.role == "admin" ? "Admin" : "Member")
                            .font(.footnote.weight(.medium))
                            .foregroundStyle(Theme.textPrimary)
                        Text(linkDetail(link))
                            .font(.caption)
                            .foregroundStyle(Theme.textSecondary)
                        Spacer()
                        if !link.isUsable {
                            Text(link.disabledAt != nil ? "disabled" : "used up")
                                .font(.caption2)
                                .foregroundStyle(Theme.textSecondary)
                        }
                    }
                    if link.isUsable {
                        Text(link.url)
                            .font(.caption2.monospaced())
                            .foregroundStyle(Theme.textSecondary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                }
                .opacity(link.isUsable ? 1 : 0.5)
                .swipeActions {
                    if link.disabledAt == nil {
                        Button("Disable", role: .destructive) {
                            guard let team else { return }
                            _Concurrency.Task {
                                await act { _ = try await api.disableJoinLink(teamId: team.id, linkId: link.id) }
                                await load()
                            }
                        }
                    }
                }
                .contextMenu {
                    if link.isUsable {
                        Button {
                            UIPasteboard.general.string = link.url
                        } label: {
                            SwiftUI.Label("Copy link", systemImage: "doc.on.doc")
                        }
                        ShareLink(item: link.url)
                    }
                }
            }
            Button {
                creatingLink = true
            } label: {
                SwiftUI.Label("New join link", systemImage: "plus")
                    .font(.footnote)
            }
        } header: {
            Text("Join links")
        } footer: {
            Text("Anyone with a link joins the team with its role. Long-press to copy or share; swipe to disable.")
        }
        .listRowBackground(Theme.panel)
    }

    private func linkDetail(_ link: JoinLink) -> String {
        var parts = ["used \(link.useCount)\(link.maxUses.map { "/\($0)" } ?? "")"]
        if let expiresAt = link.expiresAt, let date = DateFormatting.shortDate(from: expiresAt) {
            parts.append("until \(date)")
        }
        return parts.joined(separator: " · ")
    }

    @ViewBuilder
    private var githubSection: some View {
        if let github {
            Section {
                if github.appSlug.isEmpty {
                    Text("This server has no GitHub App, so pull requests are linked by hand.")
                        .font(.footnote)
                        .foregroundStyle(Theme.textSecondary)
                } else {
                    ForEach(github.installations ?? []) { inst in
                        Button {
                            if let url = URL(string: inst.manageUrl) { openURL(url) }
                        } label: {
                            HStack {
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(inst.account)
                                        .font(.callout)
                                        .foregroundStyle(Theme.textPrimary)
                                    Text(inst.suspended ? "suspended"
                                         : inst.allRepos ? "all repositories"
                                         : "\((inst.repos ?? []).count) repositories")
                                        .font(.caption)
                                        .foregroundStyle(Theme.textSecondary)
                                }
                                Spacer()
                                Image(systemName: "arrow.up.right").font(.caption)
                            }
                        }
                    }
                    if let url = URL(string: github.installUrl), !github.installUrl.isEmpty {
                        Button("Install the GitHub App") { openURL(url) }
                            .font(.footnote)
                    }
                    if !github.webhook {
                        Text("The server has no webhook secret, so the state of a pull request is not updated.")
                            .font(.caption)
                            .foregroundStyle(Theme.warmAccent)
                    }
                }
            } header: {
                Text("GitHub")
            }
            .listRowBackground(Theme.panel)
        }
    }

    private var appearanceSection: some View {
        Section {
            Picker("Appearance", selection: $appearance) {
                ForEach(Appearance.allCases) { option in
                    SwiftUI.Label(option.label, systemImage: option.icon).tag(option)
                }
            }
            .pickerStyle(.inline)
            .labelsHidden()
        } header: {
            Text("Appearance")
        } footer: {
            Text("System follows the appearance of this device.")
        }
        .listRowBackground(Theme.panel)
    }

    private var larkSection: some View {
        Section {
            ForEach(lark) { binding in
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(binding.name?.isEmpty == false ? binding.name! : binding.appId)
                            .font(.callout)
                            .foregroundStyle(Theme.textPrimary)
                        Text("\(binding.region == "lark" ? "Lark" : "Feishu") · \(binding.status)")
                            .font(.caption)
                            .foregroundStyle(Theme.textSecondary)
                    }
                }
                .swipeActions {
                    Button("Delete", role: .destructive) {
                        _Concurrency.Task {
                            await act { try await api.deleteLarkBinding(id: binding.id) }
                            await load()
                        }
                    }
                }
            }
        } header: {
            Text("Feishu / Lark")
        } footer: {
            Text("Add a bot on the web.")
        }
        .listRowBackground(Theme.panel)
    }

    // MARK: Data

    private func load() async {
        guard let team else { return }
        if let s = try? await api.settings() {
            displayName = s.displayName ?? ""
            profileDescription = s.profileDescription ?? ""
            profileSaved = true
        }
        do {
            members = try await api.members(teamId: team.id)
        } catch APIError.unauthorized {
            await app.handleUnauthorized()
            return
        } catch {
            errorMessage = message(error)
        }
        if app.canManageTeam {
            links = (try? await api.joinLinks(teamId: team.id)) ?? []
        }
        github = try? await api.github()
        lark = (try? await api.larkBindings()) ?? []
    }

    private func act(_ block: () async throws -> Void) async {
        do {
            try await block()
        } catch {
            errorMessage = message(error)
        }
    }
}

/// Creates a join link: its role, how long it works and how many times.
private struct NewJoinLinkSheet: View {
    let onCreate: (String, Int?, Int?) async -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var role = "member"
    @State private var days = 7
    @State private var limitUses = false
    @State private var maxUses = 1
    @State private var busy = false

    var body: some View {
        NavigationStack {
            Form {
                Picker("Role", selection: $role) {
                    Text("Member").tag("member")
                    Text("Admin").tag("admin")
                }
                Picker("Works for", selection: $days) {
                    Text("1 day").tag(1)
                    Text("7 days").tag(7)
                    Text("30 days").tag(30)
                    Text("Always").tag(0)
                }
                Toggle("Limit the uses", isOn: $limitUses)
                if limitUses {
                    Stepper("\(maxUses) use\(maxUses == 1 ? "" : "s")", value: $maxUses, in: 1...100)
                }
            }
            .navigationTitle("New join link")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Create") {
                        busy = true
                        _Concurrency.Task {
                            await onCreate(role, days == 0 ? nil : days, limitUses ? maxUses : nil)
                            dismiss()
                        }
                    }
                    .disabled(busy)
                }
            }
        }
        .presentationDetents([.medium])
    }
}
