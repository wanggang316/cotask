import SwiftUI

@main
struct CotaskApp: App {
    @State private var store = AppStore()
    @AppStorage(Appearance.storageKey) private var appearance = Appearance.dark

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(store)
                .tint(Theme.accent)
                .preferredColorScheme(appearance.colorScheme)
                .onOpenURL { GoogleAuth.handle($0) }
        }
    }
}
