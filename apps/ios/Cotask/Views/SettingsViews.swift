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
    /// The notification and chat preferences; nil from an older server.
    let preferences: Preferences?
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
    let projectId: String?
    /// "active" or "revoked".
    let status: String
    /// The address to set as the Request URL of the app's event subscription.
    let webhookUrl: String?
}

struct LarkBindingInput: Encodable {
    var name: String?
    var appId: String
    var appSecret: String
    var verificationToken: String
    var encryptKey: String?
    var defaultChatId: String?
    var region: String
    var agentId: String?
    var projectId: String?
}

struct LarkBindingPatch: Encodable {
    var projectId: String?

    enum CodingKeys: String, CodingKey {
        case projectId
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        if let projectId {
            try c.encode(projectId, forKey: .projectId)
        } else {
            try c.encodeNil(forKey: .projectId)
        }
    }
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

    /// Sets some preferences; the server keeps the others.
    func setPreferences(_ values: [PreferenceKey: Bool]) async throws -> UserSettings {
        let prefs = Dictionary(uniqueKeysWithValues: values.map { ($0.key.rawValue, $0.value) })
        return try await send(.PATCH, "/settings", body: ["preferences": prefs], as: UserSettings.self)
    }

    /// Sets every preference back to its default. The profile and the
    /// appearance are kept.
    func resetPreferences() async throws -> UserSettings {
        try await setPreferences(Dictionary(uniqueKeysWithValues: PreferenceKey.allCases.map { ($0, $0.defaultValue) }))
    }

    func updateTeam(id: String, name: String, slug: String) async throws -> Team {
        try await send(.PATCH, "/teams/\(id)", body: ["name": name, "slug": slug], as: Team.self)
    }

    func createLabel(name: String, color: String) async throws -> Label {
        try await send(.POST, "/labels", body: ["name": name, "color": color], as: Label.self)
    }

    func deleteLabel(id: String) async throws {
        try await sendNoContent(.DELETE, "/labels/\(id)")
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

    func createLarkBinding(_ input: LarkBindingInput) async throws -> LarkBinding {
        try await send(.POST, "/integrations/lark/bindings", body: input, as: LarkBinding.self)
    }

    func updateLarkBinding(id: String, projectId: String?) async throws -> LarkBinding {
        try await send(.PATCH, "/integrations/lark/bindings/\(id)", body: LarkBindingPatch(projectId: projectId), as: LarkBinding.self)
    }

    func deleteLarkBinding(id: String) async throws {
        try await sendNoContent(.DELETE, "/integrations/lark/bindings/\(id)")
    }
}

// MARK: - Members

/// The team: its name and slug, its members, the join links, and leaving it.
/// As Settings > Members on the web.
struct TeamSettingsView: View {
    @Environment(AppStore.self) private var app

    @State private var members: [Member] = []
    @State private var links: [JoinLink] = []
    @State private var errorMessage: String?
    @State private var creatingLink = false
    @State private var confirmingLeave = false
    @State private var removing: Member?
    @State private var teamName = ""
    @State private var teamSlug = ""
    @State private var savingTeam = false

    private let api = APIClient.shared
    private var team: Team? { app.currentTeam }
    private var meId: String? {
        if case .authenticated(let user) = app.phase { return user.id }
        return nil
    }

    private var teamChanged: Bool {
        guard let team else { return false }
        let name = teamName.trimmingCharacters(in: .whitespacesAndNewlines)
        let slug = teamSlug.trimmingCharacters(in: .whitespacesAndNewlines)
        return !name.isEmpty && !slug.isEmpty && (name != team.name || slug != team.slug)
    }

    var body: some View {
        ZStack {
            Theme.groupedBackground.ignoresSafeArea()
            List {
                if let errorMessage {
                    ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                }
                teamSection
                membersSection
                if app.canManageTeam { joinLinksSection }
                GroupSection {
                    Button("Leave \(team?.name ?? "the team")", role: .destructive) { confirmingLeave = true }
                }
            }
            .groupedListStyle()
        }
        .navigationTitle("Members")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if app.canManageTeam {
                ToolbarItem(placement: .confirmationAction) {
                    if savingTeam {
                        ProgressView()
                    } else {
                        Button("Save") { saveTeam() }
                            .fontWeight(.semibold)
                            .disabled(!teamChanged)
                    }
                }
            }
        }
        .onAppear {
            teamName = team?.name ?? ""
            teamSlug = team?.slug ?? ""
        }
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

    /// The name and the slug of the team; an owner or an admin edits them.
    private var teamSection: some View {
        GroupSection {
            if app.canManageTeam {
                LabeledContent("Name") {
                    TextField("Team name", text: $teamName)
                        .multilineTextAlignment(.trailing)
                        .foregroundStyle(Theme.textPrimary)
                }
                LabeledContent("Slug") {
                    TextField("slug", text: $teamSlug)
                        .multilineTextAlignment(.trailing)
                        .foregroundStyle(Theme.textPrimary)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }
            } else {
                LabeledContent("Name", value: team?.name ?? "")
                LabeledContent("Slug", value: team?.slug ?? "")
            }
        } header: {
            Text("Team")
        } footer: {
            Text(app.canManageTeam
                 ? "The slug is the short name of the team, in lowercase."
                 : "An owner or an admin of the team changes its name.")
        }
    }

    private var membersSection: some View {
        GroupSection("Members of \(team?.name ?? "the team")") {
            ForEach(members) { member in
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(member.name + (member.userId == meId ? " (you)" : ""))
                            .font(.body)
                            .foregroundStyle(Theme.textPrimary)
                        Text(member.email)
                            .font(.subheadline)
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
                            .font(.body)
                        }
                    } else {
                        Text(member.role.title)
                            .font(.body)
                            .foregroundStyle(Theme.textSecondary)
                    }
                }
            }
        }
    }

    private var joinLinksSection: some View {
        GroupSection {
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
            }
        } header: {
            Text("Join links")
        } footer: {
            Text("Anyone with a link joins the team with its role. Long-press to copy or share; swipe to disable.")
        }
    }

    private func linkDetail(_ link: JoinLink) -> String {
        var parts = ["used \(link.useCount)\(link.maxUses.map { "/\($0)" } ?? "")"]
        if let expiresAt = link.expiresAt, let date = DateFormatting.shortDate(from: expiresAt) {
            parts.append("until \(date)")
        }
        return parts.joined(separator: " · ")
    }

    // MARK: Data

    private func load() async {
        guard let team else { return }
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
    }

    private func saveTeam() {
        guard let team else { return }
        savingTeam = true
        _Concurrency.Task {
            do {
                let updated = try await api.updateTeam(
                    id: team.id,
                    name: teamName.trimmingCharacters(in: .whitespacesAndNewlines),
                    slug: teamSlug.trimmingCharacters(in: .whitespacesAndNewlines)
                )
                app.replaceTeam(updated)
                teamName = updated.name
                teamSlug = updated.slug
            } catch {
                errorMessage = message(error)
            }
            savingTeam = false
        }
    }

    private func act(_ block: () async throws -> Void) async {
        do {
            try await block()
        } catch {
            errorMessage = message(error)
        }
    }
}

// MARK: - Integrations

/// GitHub and Feishu / Lark, as Settings > Integrations on the web.
struct IntegrationsView: View {
    @Environment(AppStore.self) private var app
    @Environment(\.openURL) private var openURL

    @State private var github: GitHubConnection?
    @State private var lark: [LarkBinding] = []
    @State private var agents: [Agent] = []
    @State private var connectingLark = false
    @State private var errorMessage: String?

    private let api = APIClient.shared
    private var meId: String? {
        if case .authenticated(let user) = app.phase { return user.id }
        return nil
    }

    var body: some View {
        ZStack {
            Theme.groupedBackground.ignoresSafeArea()
            List {
                if let errorMessage {
                    ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                }
                githubSection
                if !lark.isEmpty || app.canManageTeam { larkSection }
            }
            .groupedListStyle()
        }
        .navigationTitle("Integrations")
        .navigationBarTitleDisplayMode(.inline)
        .task { await load() }
        .refreshable { await load() }
        .sheet(isPresented: $connectingLark) {
            NewLarkBindingSheet(
                agents: agents.filter { $0.ownerId == meId && !$0.isArchived },
                projects: app.data.projects.filter { !$0.isArchived }
            ) { input in
                do {
                    lark.append(try await api.createLarkBinding(input))
                    return nil
                } catch {
                    return message(error)
                }
            }
        }
    }

    @ViewBuilder
    private var githubSection: some View {
        if let github {
            GroupSection {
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
                                        .font(.body)
                                        .foregroundStyle(Theme.textPrimary)
                                    Text(inst.suspended ? "suspended"
                                         : inst.allRepos ? "all repositories"
                                         : "\((inst.repos ?? []).count) repositories")
                                        .font(.subheadline)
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
            } footer: {
                Text("Pull requests of the repositories show their live state and checks on the issues, and a merge ends the issue.")
            }
        }
    }

    private var larkSection: some View {
        GroupSection {
            ForEach(lark) { binding in
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(binding.name?.isEmpty == false ? binding.name! : binding.appId)
                            .font(.body)
                            .foregroundStyle(Theme.textPrimary)
                        Text("\(binding.region == "lark" ? "Lark" : "Feishu") · \(binding.status) · \(binding.appId)")
                            .font(.subheadline)
                            .foregroundStyle(Theme.textSecondary)
                        let eligible = app.data.projects.filter { !$0.isArchived && binding.agentId != nil && $0.botAgentId == binding.agentId }
                        let pinned = binding.projectId.flatMap { pid in app.data.projects.first { $0.id == pid } }
                        let stalePin = binding.projectId != nil && (pinned == nil || pinned?.isArchived == true || pinned?.botAgentId != binding.agentId)
                        let ambiguous = binding.projectId == nil && eligible.count > 1
                        if stalePin {
                            Text("Pinned project no longer uses this bot agent; reassign to resume.")
                                .font(.caption)
                                .foregroundStyle(.red)
                        } else if ambiguous {
                            Text("Shared across multiple projects; pin a project to allow unmuting.")
                                .font(.caption)
                                .foregroundStyle(Theme.warmAccent)
                        } else if let pinned {
                            Text("Project: \(pinned.name) (\(pinned.key))")
                                .font(.caption)
                                .foregroundStyle(Theme.textSecondary)
                        }
                        if app.canManageTeam && binding.agentId != nil && !eligible.isEmpty {
                            Menu {
                                Button("Unpinned") {
                                    assignProject(binding: binding, projectId: nil)
                                }
                                ForEach(eligible) { project in
                                    Button("\(project.name) (\(project.key))") {
                                        assignProject(binding: binding, projectId: project.id)
                                    }
                                }
                            } label: {
                                Text(binding.projectId == nil ? "Pin project…" : "Change project…")
                                    .font(.caption)
                            }
                        }
                        if let url = binding.webhookUrl, !url.isEmpty {
                            Text(url)
                                .font(.caption.monospaced())
                                .foregroundStyle(Theme.textSecondary)
                                .lineLimit(1)
                                .truncationMode(.middle)
                        }
                    }
                    Spacer(minLength: 0)
                    if let url = binding.webhookUrl, !url.isEmpty {
                        Button {
                            UIPasteboard.general.string = url
                        } label: {
                            Image(systemName: "doc.on.doc")
                        }
                        .buttonStyle(.borderless)
                        .accessibilityLabel("Copy the webhook address")
                    }
                }
                .swipeActions {
                    Button("Delete", role: .destructive) {
                        _Concurrency.Task {
                            do {
                                try await api.deleteLarkBinding(id: binding.id)
                            } catch {
                                errorMessage = message(error)
                            }
                            await load()
                        }
                    }
                }
            }
            if app.canManageTeam {
                Button {
                    connectingLark = true
                } label: {
                    SwiftUI.Label("Connect Feishu", systemImage: "plus")
                }
            }
        } header: {
            Text("Feishu / Lark")
        } footer: {
            Text(app.canManageTeam
                 ? "Messages to the bot go to a chat with the chosen agent. Set the webhook address as the Request URL of the app's event subscription."
                 : "An owner or an admin of the team connects Feishu.")
        }
    }

    private func load() async {
        github = try? await api.github()
        lark = (try? await api.larkBindings()) ?? []
        if app.canManageTeam { agents = (try? await api.agents()) ?? [] }
    }

    private func assignProject(binding: LarkBinding, projectId: String?) {
        _Concurrency.Task {
            do {
                let updated = try await api.updateLarkBinding(id: binding.id, projectId: projectId)
                if let idx = lark.firstIndex(where: { $0.id == updated.id }) {
                    lark[idx] = updated
                }
            } catch {
                errorMessage = message(error)
            }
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
        FormSheet(
            title: "New join link",
            submitIcon: "arrow.up",
            submitLabel: "Create",
            canSubmit: !busy,
            submitting: busy,
            onClose: { dismiss() },
            onSubmit: {
                busy = true
                _Concurrency.Task {
                    await onCreate(role, days == 0 ? nil : days, limitUses ? maxUses : nil)
                    dismiss()
                }
            }
        ) {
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
        .presentationDetents([.medium])
    }
}

// MARK: - Feishu / Lark

private struct NewLarkBindingSheet: View {
    /// The agents of the user: a message from the bot goes to a chat of the
    /// user with the agent.
    let agents: [Agent]
    let projects: [Project]
    /// Returns the error, or nil when the bot is connected.
    let onCreate: (LarkBindingInput) async -> String?

    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var appId = ""
    @State private var appSecret = ""
    @State private var verificationToken = ""
    @State private var encryptKey = ""
    @State private var defaultChatId = ""
    @State private var region = "feishu"
    @State private var agentId = ""
    @State private var projectId = ""
    @State private var busy = false
    @State private var errorMessage: String?

    private var eligibleProjects: [Project] {
        guard !agentId.isEmpty else { return [] }
        return projects.filter { !$0.isArchived && $0.botAgentId == agentId }
    }

    private static let steps = [
        "Create a custom app in the Feishu/Lark developer console.",
        "Enable the bot capability and add it to the target chats.",
        "Grant message scopes (im:message, im:message:send_as_bot).",
        "Under Event Subscriptions, set the Request URL to the webhook address shown after connecting.",
        "Copy the App ID, App Secret, Verification Token (and Encrypt Key if enabled).",
    ]

    private var valid: Bool {
        !appId.trimmed.isEmpty && !appSecret.trimmed.isEmpty && !verificationToken.trimmed.isEmpty
    }

    var body: some View {
        FormSheet(
            title: "Connect Feishu",
            submitIcon: "arrow.up",
            submitLabel: "Connect",
            canSubmit: valid && !busy,
            submitting: busy,
            onClose: { dismiss() },
            onSubmit: connect
        ) {
            if let errorMessage {
                GroupSection {
                    Text(errorMessage)
                        .font(.callout)
                        .foregroundStyle(.red)
                }
            }
            GroupSection {
                ForEach(Array(Self.steps.enumerated()), id: \.offset) { index, step in
                    Text("\(index + 1). \(step)")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            } header: {
                Text("In the developer console")
            }
            GroupSection {
                TextField("Name (optional)", text: $name)
                Picker("Region", selection: $region) {
                    Text("Feishu (China)").tag("feishu")
                    Text("Lark (International)").tag("lark")
                }
                TextField("App ID", text: $appId)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                SecureField("App Secret", text: $appSecret)
                TextField("Verification Token", text: $verificationToken)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("Encrypt Key (optional)", text: $encryptKey)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                TextField("Default Chat ID (optional)", text: $defaultChatId)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
            GroupSection {
                AgentPicker(title: "Agent", agents: agents, selection: $agentId,
                            emptyTitle: "No agent (route manually)")
                if !eligibleProjects.isEmpty {
                    Picker("Project", selection: $projectId) {
                        Text("Auto (single project)").tag("")
                        ForEach(eligibleProjects) { project in
                            Text("\(project.name) (\(project.key))").tag(project.id)
                        }
                    }
                }
            }
        }
        .onChange(of: agentId) { _, _ in
            projectId = ""
        }
    }

    private func connect() {
        busy = true
        let input = LarkBindingInput(
            name: name.trimmed.nilIfEmpty,
            appId: appId.trimmed,
            appSecret: appSecret.trimmed,
            verificationToken: verificationToken.trimmed,
            encryptKey: encryptKey.trimmed.nilIfEmpty,
            defaultChatId: defaultChatId.trimmed.nilIfEmpty,
            region: region,
            agentId: agentId.nilIfEmpty,
            projectId: projectId.nilIfEmpty
        )
        _Concurrency.Task {
            errorMessage = await onCreate(input)
            busy = false
            if errorMessage == nil { dismiss() }
        }
    }
}

private extension String {
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }
    var nilIfEmpty: String? { isEmpty ? nil : self }
}

/// The choice of the appearance: three cards side by side, each with an icon
/// and its name; the selected one has the accent border.
struct AppearancePicker: View {
    @Binding var selection: Appearance

    var body: some View {
        HStack(spacing: 10) {
            // In the order of the web settings.
            ForEach([Appearance.light, .dark, .system]) { option in
                let selected = option == selection
                Button {
                    withAnimation(.easeOut(duration: 0.15)) { selection = option }
                } label: {
                    VStack(spacing: 8) {
                        Image(systemName: option.icon)
                            .font(.title2)
                            .foregroundStyle(selected ? Theme.accent : Theme.textSecondary)
                            .frame(height: 28)
                        Text(option.label)
                            .font(.subheadline.weight(selected ? .semibold : .regular))
                            .foregroundStyle(Theme.textPrimary)
                    }
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 16)
                    .background {
                        let shape = RoundedRectangle(cornerRadius: GroupedMetrics.cornerRadius, style: .continuous)
                        ZStack {
                            shape.fill(Theme.groupedRow)
                            if selected { shape.fill(Theme.accent.opacity(0.12)) }
                        }
                    }
                    .overlay(
                        RoundedRectangle(cornerRadius: GroupedMetrics.cornerRadius, style: .continuous)
                            .strokeBorder(selected ? Theme.accent : Color.clear, lineWidth: 2)
                    )
                    .contentShape(RoundedRectangle(cornerRadius: GroupedMetrics.cornerRadius, style: .continuous))
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(selected ? .isSelected : [])
            }
        }
    }
}
