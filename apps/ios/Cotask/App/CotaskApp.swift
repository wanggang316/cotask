import SwiftUI

@main
struct CotaskApp: App {
    @State private var store = AppStore()

    var body: some Scene {
        WindowGroup {
            RootView()
                .environment(store)
                .tint(Theme.accent)
                .preferredColorScheme(.dark)
                .onOpenURL { GoogleAuth.handle($0) }
        }
    }
}
