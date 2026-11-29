import GoogleSignIn
import UIKit

/// Google sign-in on the device. The client ID comes from the build config
/// (`GIDClientID` in Info.plist, from `GOOGLE_IOS_CLIENT_ID`).
enum GoogleAuth {
    enum Failure: Error, LocalizedError {
        case notConfigured
        case noWindow
        case noToken

        var errorDescription: String? {
            switch self {
            case .notConfigured: return "This build has no Google sign-in."
            case .noWindow: return "Cannot show Google sign-in."
            case .noToken: return "Google did not return an account."
            }
        }
    }

    /// The iOS client ID of the build; nil when the build has none.
    static var clientID: String? {
        guard let id = Bundle.main.object(forInfoDictionaryKey: "GIDClientID") as? String,
              !id.trimmingCharacters(in: .whitespaces).isEmpty
        else { return nil }
        return id
    }

    /// Lets the person pick a Google account and returns its ID token. It
    /// returns nil when the person cancels.
    @MainActor
    static func idToken() async throws -> String? {
        guard let clientID else { throw Failure.notConfigured }
        GIDSignIn.sharedInstance.configuration = GIDConfiguration(clientID: clientID)
        guard let presenter = topViewController() else { throw Failure.noWindow }
        do {
            let result = try await GIDSignIn.sharedInstance.signIn(withPresenting: presenter)
            guard let token = result.user.idToken?.tokenString else { throw Failure.noToken }
            return token
        } catch let error as GIDSignInError where error.code == .canceled {
            return nil
        }
    }

    /// Gives the app a URL that the Google sign-in flow opens.
    static func handle(_ url: URL) {
        _ = GIDSignIn.sharedInstance.handle(url)
    }

    @MainActor
    private static func topViewController() -> UIViewController? {
        let window = UIApplication.shared.connectedScenes
            .compactMap { $0 as? UIWindowScene }
            .flatMap(\.windows)
            .first(where: \.isKeyWindow)
        var top = window?.rootViewController
        while let presented = top?.presentedViewController {
            top = presented
        }
        return top
    }
}
