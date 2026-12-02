import SwiftUI
import UIKit

/// Colors from hex. All colors are defined from hex so the
/// app renders identically regardless of asset catalogs.
extension Color {
    init(hex: String) {
        let hex = hex.trimmingCharacters(in: CharacterSet.alphanumerics.inverted)
        var int: UInt64 = 0
        Scanner(string: hex).scanHexInt64(&int)
        let a, r, g, b: UInt64
        switch hex.count {
        case 3: // RGB (12-bit)
            (a, r, g, b) = (255, (int >> 8) * 17, (int >> 4 & 0xF) * 17, (int & 0xF) * 17)
        case 6: // RGB (24-bit)
            (a, r, g, b) = (255, int >> 16, int >> 8 & 0xFF, int & 0xFF)
        case 8: // ARGB (32-bit)
            (a, r, g, b) = (int >> 24, int >> 16 & 0xFF, int >> 8 & 0xFF, int & 0xFF)
        default:
            (a, r, g, b) = (255, 240, 240, 241)
        }
        self.init(
            .sRGB,
            red: Double(r) / 255,
            green: Double(g) / 255,
            blue: Double(b) / 255,
            opacity: Double(a) / 255
        )
    }
}

extension Color {
    /// A color that follows the light or dark appearance of the view.
    init(light: Color, dark: Color) {
        self.init(uiColor: UIColor { traits in
            traits.userInterfaceStyle == .light ? UIColor(light) : UIColor(dark)
        })
    }
}

/// The appearance the user picked in the settings: light, dark, or the
/// appearance of the system. Kept on the device, as on the web.
enum Appearance: String, CaseIterable, Identifiable {
    case system, light, dark

    static let storageKey = "appearance"

    var id: String { rawValue }

    var label: String {
        switch self {
        case .system: return "System"
        case .light: return "Light"
        case .dark: return "Dark"
        }
    }

    var icon: String {
        switch self {
        case .system: return "circle.lefthalf.filled"
        case .light: return "sun.max"
        case .dark: return "moon"
        }
    }

    var colorScheme: ColorScheme? {
        switch self {
        case .system: return nil
        case .light: return .light
        case .dark: return .dark
        }
    }
}

/// App theme tokens: "Clear Sky", the theme of the web app. White and a grey
/// close to black, with the blue, green and amber of the logo's cards as the
/// only colours. Keep them in step with apps/web/src/index.css.
enum Theme {
    // Surfaces
    static let background = Color(light: Color(hex: "#FFFFFF"), dark: Color(hex: "#121212"))
    static let surface = Color(light: Color(hex: "#FAFAFA"), dark: Color(hex: "#161616"))
    static let panel = Color(light: Color(hex: "#FFFFFF"), dark: Color(hex: "#1B1B1B"))
    static let border = Color(light: Color.black.opacity(0.09), dark: Color.white.opacity(0.08))

    // Grouped pages (settings-like lists and forms), as in iOS: a grey page
    // with white groups in light mode; in dark mode the near-black page of
    // the theme with lighter groups (the web's "elevated" grey), so the
    // groups always stand out from the page.
    static let groupedBackground = Color(light: Color(hex: "#F2F2F7"), dark: Color(hex: "#121212"))
    static let groupedRow = Color(light: Color(hex: "#FFFFFF"), dark: Color(hex: "#222222"))

    // Text
    static let textPrimary = Color(light: Color(hex: "#1C1C1F"), dark: Color(hex: "#E8E8E8"))
    static let textSecondary = Color(light: Color(hex: "#5F6168"), dark: Color(hex: "#8E8E93"))

    // Accents: the blue and the amber of the logo
    static let accent = Color(light: Color(hex: "#2554E8"), dark: Color(hex: "#3B72FF"))
    static let warmAccent = Color(light: Color(hex: "#E88A0C"), dark: Color(hex: "#F59E1B"))

    // Feedback
    static let danger = Color(light: Color(hex: "#E5484D"), dark: Color(hex: "#F2545B"))
    static let success = Color(light: Color(hex: "#16A866"), dark: Color(hex: "#22C27A"))

    // Status colors, from the logo's cards
    static func status(_ s: TaskStatus) -> Color {
        switch s {
        case .backlog: return Color(hex: "#8A92A3")
        case .todo: return Color(hex: "#5B8BFF")
        case .inProgress: return Color(hex: "#F5A524")
        case .done: return Color(hex: "#22C27A")
        case .canceled: return Color(hex: "#6B7385")
        }
    }

    // Room status colors, as in the web app.
    static func roomStatus(_ s: RoomStatus) -> Color {
        switch s {
        case .idle: return Color(hex: "#8A92A3")
        case .working: return accent
        case .needsInput: return warmAccent
        case .error: return danger
        case .done: return success
        }
    }

    // Priority colors
    static func priority(_ p: Priority) -> Color {
        switch p {
        case .urgent: return Color(hex: "#F2545B")
        case .high: return Color(hex: "#FF8A1F")
        case .medium: return Color(hex: "#F5B82E")
        case .low: return Color(hex: "#7D8597")
        case .none: return Color(hex: "#6B7385")
        }
    }

    /// Parses a project/label color string ("#RRGGBB" or named fallback).
    static func custom(_ hex: String, fallback: Color = Theme.accent) -> Color {
        let trimmed = hex.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty else { return fallback }
        if trimmed.hasPrefix("#") || trimmed.allSatisfy({ $0.isHexDigit }) {
            return Color(hex: trimmed)
        }
        return fallback
    }
}

// MARK: - Reusable view styling

/// Card-style panel background used throughout the app. It takes the colour
/// of the rows of a grouped list, so a card on a grouped page looks like a group.
struct PanelBackground: ViewModifier {
    func body(content: Content) -> some View {
        content
            .background(Theme.groupedRow)
            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .strokeBorder(Theme.border, lineWidth: 1)
            )
    }
}

extension View {
    func panel() -> some View { modifier(PanelBackground()) }
}

extension View {
    /// The look of a grouped list or form: the system inset grouped style on
    /// the grouped page colour of the theme. Give the rows
    /// `.listRowBackground(Theme.groupedRow)`.
    func groupedListStyle() -> some View {
        self
            .listStyle(.insetGrouped)
            .scrollContentBackground(.hidden)
            .background(Theme.groupedBackground.ignoresSafeArea())
    }
}
