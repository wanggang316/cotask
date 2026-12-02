import SwiftUI

/// Auth gate. Routes between the loading splash, login, register and the
/// team gate of the authenticated session based on `AppStore.phase`.
struct RootView: View {
    @Environment(AppStore.self) private var store

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()

            switch store.phase {
            case .loading:
                LoadingView()
            case .login:
                AuthView(mode: .login)
            case .register:
                AuthView(mode: .register)
            case .authenticated(let user):
                TeamGateView(user: user)
            }
        }
        .task {
            if case .loading = store.phase {
                await store.bootstrap()
            }
        }
        // React to a session expiry surfaced from data calls.
        .onChange(of: store.data.sessionExpired) { _, expired in
            if expired {
                store.data.sessionExpired = false
                _Concurrency.Task { await store.handleUnauthorized() }
            }
        }
        .animation(.easeInOut(duration: 0.25), value: phaseKey)
    }

    private var phaseKey: Int {
        switch store.phase {
        case .loading: return 0
        case .login: return 1
        case .register: return 2
        case .authenticated: return 3
        }
    }
}

struct LoadingView: View {
    var body: some View {
        // The mark of the launch screen, at the same size and place, so the
        // launch screen carries straight on into this view.
        Image("LogoMark")
            .accessibilityLabel("Cotask")
            .overlay(alignment: .bottom) {
                ProgressView()
                    .tint(Theme.textSecondary)
                    .offset(y: 44)
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .ignoresSafeArea()
    }
}
