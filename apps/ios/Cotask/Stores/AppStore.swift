import Foundation
import SwiftUI
import Observation

/// Top-level auth + session state. Drives the auth gate and holds the current
/// user. Owns the shared `TaskStore` so child views share one source of truth.
@MainActor
@Observable
final class AppStore {
    enum Phase: Equatable {
        case loading            // checking /auth/status and stored token
        case login              // instance initialized, needs login
        case register           // first-run, no user yet
        case authenticated(User)
    }

    /// The team gate inside `.authenticated`. Team-scoped data loads only
    /// in `.selected`.
    enum TeamPhase: Equatable {
        case loading
        case failed(String)
        case noTeam             // the user is a member of no team
        case picking            // the user must choose one of `teams`
        case selected(Team)
    }

    var phase: Phase = .loading
    var teamPhase: TeamPhase = .loading
    var teams: [Team] = []
    var authError: String?
    var isSubmitting = false
    /// Whether to offer Google sign-in: the build and the server have it.
    var googleEnabled = false

    let api: APIClient
    let data: TaskStore
    /// The inbox of the user in the selected team.
    let inbox: InboxStore

    var sessionExpired: Bool {
        guard case .authenticated = phase else { return false }
        return api.loginExpired
    }

    init(api: APIClient = .shared) {
        self.api = api
        self.data = TaskStore(api: api)
        self.inbox = InboxStore(api: api)
    }

    /// Reads the signed-in user again, such as after the profile changed.
    func refreshUser() async {
        guard case .authenticated = phase, let user = try? await api.me() else { return }
        phase = .authenticated(user)
    }

    /// Determines the launch route: validate any stored token, otherwise check
    /// whether the instance has been initialized to pick login vs register.
    func bootstrap() async {
        phase = .loading
        authError = nil

        // If we have a token, try to resume the session.
        if await api.hasToken {
            do {
                let user = try await api.me()
                phase = .authenticated(user)
                return
            } catch APIError.unauthorized {
                // token invalid; fall through to status check
                _ = await api.consumeLoginExpiry()
            } catch {
                // network error — still try to route via status below
            }
        }

        do {
            let status = try await api.authStatus()
            phase = status.initialized ? .login : .register
        } catch {
            // Default to login if we cannot determine status.
            phase = .login
            authError = error.localizedDescription
        }
    }

    func login(email: String, password: String) async {
        isSubmitting = true
        authError = nil
        defer { isSubmitting = false }
        do {
            let resp = try await api.login(email: email, password: password)
            phase = .authenticated(resp.user)
        } catch {
            authError = (error as? APIError)?.errorDescription ?? error.localizedDescription
        }
    }

    func register(email: String, password: String, name: String) async {
        isSubmitting = true
        authError = nil
        defer { isSubmitting = false }
        do {
            let resp = try await api.register(email: email, password: password, name: name)
            phase = .authenticated(resp.user)
        } catch {
            authError = (error as? APIError)?.errorDescription ?? error.localizedDescription
        }
    }

    /// Asks the server whether it has Google sign-in, when the build has it.
    func loadGoogleConfig() async {
        guard GoogleAuth.clientID != nil else {
            googleEnabled = false
            return
        }
        googleEnabled = ((try? await api.googleConfig()) ?? nil) != nil
    }

    func signInWithGoogle() async {
        authError = nil
        do {
            guard let idToken = try await GoogleAuth.idToken() else { return }
            isSubmitting = true
            defer { isSubmitting = false }
            let resp = try await api.googleSignIn(idToken: idToken)
            phase = .authenticated(resp.user)
        } catch APIError.unauthorized {
            authError = "The server did not accept the Google account."
        } catch {
            authError = (error as? APIError)?.errorDescription ?? error.localizedDescription
        }
    }

    // MARK: - Team

    var currentTeam: Team? {
        if case .selected(let team) = teamPhase { return team }
        return nil
    }

    /// Fetches the teams of the user and selects one without asking when the
    /// remembered team is still in the list, or when there is only one team.
    func loadTeams() async {
        guard case .authenticated(let user) = phase else { return }
        teamPhase = .loading
        do {
            let teams = try await api.teams()
            self.teams = teams
            let remembered = UserDefaults.standard.string(forKey: Self.teamKey(user))
            if let team = teams.first(where: { $0.id == remembered }) ?? (teams.count == 1 ? teams.first : nil) {
                await selectTeam(team)
            } else {
                teamPhase = teams.isEmpty ? .noTeam : .picking
            }
        } catch APIError.unauthorized {
            await handleUnauthorized()
        } catch {
            teamPhase = .failed((error as? APIError)?.errorDescription ?? error.localizedDescription)
        }
    }

    /// Refreshes the team list for the picker. Keeps the current selection.
    func refreshTeams() async {
        do {
            teams = try await api.teams()
        } catch APIError.unauthorized {
            await handleUnauthorized()
        } catch {
            // Keep the last list; the picker still works with it.
        }
    }

    /// Selects a team, remembers it, and drops the data of the previous team.
    func selectTeam(_ team: Team) async {
        guard case .authenticated(let user) = phase else { return }
        if currentTeam?.id == team.id { return }
        await api.setTeam(team.id)
        UserDefaults.standard.set(team.id, forKey: Self.teamKey(user))
        data.reset()
        inbox.reset()
        teamPhase = .selected(team)
    }

    /// Puts a team that changed (its name or slug) in place of the old one.
    /// The role of the caller is kept when the server leaves it out.
    func replaceTeam(_ team: Team) {
        let role = team.role ?? teams.first(where: { $0.id == team.id })?.role ?? currentTeam?.role
        let updated = Team(
            id: team.id, name: team.name, slug: team.slug,
            createdAt: team.createdAt, updatedAt: team.updatedAt, role: role
        )
        if let index = teams.firstIndex(where: { $0.id == updated.id }) {
            teams[index] = updated
        }
        if currentTeam?.id == updated.id {
            teamPhase = .selected(updated)
        }
    }

    private static func teamKey(_ user: User) -> String {
        "selectedTeamID.\(user.id)"
    }

    private func clearTeam() async {
        await api.setTeam(nil)
        teams = []
        teamPhase = .loading
    }

    func logout() async {
        // The device stops getting the pushes of this person: first, while
        // the request is still signed in.
        if let token = PushNotifications.shared.deviceToken {
            try? await api.removeDevice(token: token)
            PushNotifications.shared.forgetToken()
        }
        await api.setToken(nil)
        await clearTeam()
        data.reset()
        inbox.reset()
        // Re-evaluate route (will land on login since instance is initialized).
        await bootstrap()
    }

    // MARK: - Push notifications

    /// Sends the APNs token of the device to the server. It is sent at each
    /// launch, because a token can change.
    func registerDevice(token: String) async {
        do {
            try await api.registerDevice(token: token, environment: apsEnvironment,
                                         bundleId: Bundle.main.bundleIdentifier ?? "")
        } catch APIError.unauthorized {
            await handleUnauthorized()
        } catch {
            // The next launch sends it again.
        }
    }

    /// Opens the task of a push that the person tapped: selects the team of
    /// the push, then asks the inbox to open the task. A push of a team that
    /// the person left opens nothing.
    func open(_ route: PushRoute) async {
        if currentTeam?.id != route.teamId {
            if !teams.contains(where: { $0.id == route.teamId }) { await refreshTeams() }
            guard let team = teams.first(where: { $0.id == route.teamId }) else { return }
            await selectTeam(team)
        }
        inbox.requestedTaskId = route.taskId
    }

    /// Central handler for 401s bubbled up from data calls.
    func handleUnauthorized() async {
        guard let ended = await api.consumeLoginExpiry(), api.loginID == ended else { return }
        teams = []
        teamPhase = .loading
        data.reset()
        inbox.reset()
        phase = .login
        authError = "Your session expired. Please sign in again."
    }
}
