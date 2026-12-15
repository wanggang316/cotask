import SwiftUI

@main
struct CotaskApp: App {
    @UIApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @State private var store = AppStore()
    @AppStorage(Appearance.storageKey) private var appearance = Appearance.dark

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
        }
    }
}
