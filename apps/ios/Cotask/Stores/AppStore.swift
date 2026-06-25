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

    var phase: Phase = .loading
    var authError: String?
    var isSubmitting = false

    let api: APIClient
    let data: TaskStore

    init(api: APIClient = .shared) {
        self.api = api
        self.data = TaskStore(api: api)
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
                await api.setToken(nil)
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

    func logout() async {
        await api.setToken(nil)
        data.reset()
        // Re-evaluate route (will land on login since instance is initialized).
        await bootstrap()
    }

    /// Central handler for 401s bubbled up from data calls.
    func handleUnauthorized() async {
        await api.setToken(nil)
        data.reset()
        phase = .login
        authError = "Your session expired. Please sign in again."
    }
}
