import SwiftUI

@main
struct CotaskApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @State private var store = AppStore()
    @AppStorage(Appearance.storageKey) private var appearance = Appearance.dark
    @Environment(\.scenePhase) private var scenePhase

    init() {
        StreamWaker.shared.start()
    }

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(store)
                // Navigation bar buttons, the tab bar and other system chrome
                // use the text colour; blue is kept for the controls that set
                // the accent themselves.
                .tint(Theme.textPrimary)
                .preferredColorScheme(appearance.colorScheme)
                .onOpenURL { GoogleAuth.handle($0) }
                // A stream that iOS closed in the background opens again
                // at once, without waiting for its pause (ADR 0017).
                .onChange(of: scenePhase) { _, phase in
                    if phase == .active { StreamWaker.wake() }
                }
        }
    }
}
