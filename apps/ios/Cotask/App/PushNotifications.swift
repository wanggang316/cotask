import Foundation
import Observation
import UIKit
import UserNotifications
import os

/// The task that a push opens: the server sends the team and the task of a
/// needs-input notification. See docs/plans/ios-push.md.
struct PushRoute: Equatable {
    let teamId: String
    let taskId: String

    /// Reads the route of the payload of a push; nil for a payload that has
    /// none.
    init?(userInfo: [AnyHashable: Any]) {
        guard let team = userInfo["teamId"] as? String, !team.isEmpty,
              let task = userInfo["taskId"] as? String, !task.isEmpty else { return nil }
        teamId = team
        taskId = task
    }

    init(teamId: String, taskId: String) {
        self.teamId = teamId
        self.taskId = taskId
    }
}

/// The APNs environment of the build, as the server must address the token:
/// `CotaskAPSEnvironment` of Info.plist, which `APS_ENVIRONMENT` of
/// Config/Cotask.xcconfig sets with the entitlement.
let apsEnvironment: String = {
    if let env = Bundle.main.object(forInfoDictionaryKey: "CotaskAPSEnvironment") as? String,
       env == "development" || env == "production" {
        return env
    }
    #if DEBUG
    return "development"
    #else
    return "production"
    #endif
}()

/// The push notifications of the app: the permission, the device token and
/// the taps on a push. The app delegate and the notification center report
/// here; the views read `deviceToken` and `pendingRoute`.
@MainActor
@Observable
final class PushNotifications: NSObject {
    static let shared = PushNotifications()

    /// The APNs token of the device, in hex, once iOS gave it.
    private(set) var deviceToken: String?
    /// The task of a push that the person tapped, until the app opens it.
    var pendingRoute: PushRoute?
    /// Counts the pushes that came while the app was open, so the inbox can
    /// read itself again.
    private(set) var foregroundPushes = 0

    private static let log = Logger(subsystem: "com.gumpw.cotask", category: "push")

    /// Asks for the permission once, then registers with APNs at each launch:
    /// the token can change. A person who said no is not asked again.
    func register() async {
        let center = UNUserNotificationCenter.current()
        var status = await center.notificationSettings().authorizationStatus
        if status == .notDetermined {
            let granted = (try? await center.requestAuthorization(options: [.alert, .badge, .sound])) ?? false
            status = granted ? .authorized : .denied
        }
        switch status {
        case .authorized, .provisional, .ephemeral:
            UIApplication.shared.registerForRemoteNotifications()
        default:
            break
        }
    }

    func didRegister(token: Data) {
        deviceToken = token.map { String(format: "%02x", $0) }.joined()
    }

    func didFailToRegister(_ error: Error) {
        Self.log.error("APNs registration failed: \(error.localizedDescription, privacy: .public)")
    }

    /// Forgets the token at sign-out; the next sign-in registers it again.
    func forgetToken() {
        deviceToken = nil
    }

    fileprivate func opened(_ route: PushRoute) {
        pendingRoute = route
    }

    fileprivate func receivedInForeground() {
        foregroundPushes += 1
    }
}

extension PushNotifications: UNUserNotificationCenterDelegate {
    /// A push that comes while the app is open shows as a banner too.
    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        willPresent notification: UNNotification
    ) async -> UNNotificationPresentationOptions {
        await receivedInForeground()
        return [.banner, .list, .sound, .badge]
    }

    /// A tap on a push opens its task.
    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter,
        didReceive response: UNNotificationResponse
    ) async {
        guard let route = PushRoute(userInfo: response.notification.request.content.userInfo) else { return }
        await opened(route)
    }
}

/// The app delegate: APNs reports the token of the device to it.
final class AppDelegate: NSObject, UIApplicationDelegate {
    func application(
        _ application: UIApplication,
        didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
    ) -> Bool {
        // Set before the launch ends, so a tap that launched the app arrives.
        UNUserNotificationCenter.current().delegate = PushNotifications.shared
        return true
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data) {
        PushNotifications.shared.didRegister(token: deviceToken)
    }

    func application(_ application: UIApplication, didFailToRegisterForRemoteNotificationsWithError error: Error) {
        PushNotifications.shared.didFailToRegister(error)
    }
}
