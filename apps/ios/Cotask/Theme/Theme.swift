import SwiftUI

/// Centralized Linear-style dark palette. All colors are defined from hex so the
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

/// App theme tokens.
enum Theme {
    // Surfaces
    static let background = Color(hex: "#08090A")
    static let surface = Color(hex: "#0D0E10")
    static let panel = Color(hex: "#141517")
    static let border = Color.white.opacity(0.08)

    // Text
    static let textPrimary = Color(hex: "#F0F0F1")
    static let textSecondary = Color(hex: "#8A8F98")

    // Accents
    static let accent = Color(hex: "#6E6AD8")
    static let warmAccent = Color(hex: "#D97757")

    // Status colors
    static func status(_ s: TaskStatus) -> Color {
        switch s {
        case .backlog: return Color(hex: "#8A8F98")
        case .todo: return Color(hex: "#5A82D6")
        case .inProgress: return Color(hex: "#F2C94C")
        case .done: return Color(hex: "#5E9E6E")
        case .canceled: return Color(hex: "#62666D")
        }
    }

    // Room status colors, as in the web app.
    static func roomStatus(_ s: RoomStatus) -> Color {
        switch s {
        case .idle: return Color(hex: "#8A8F98")
        case .working: return accent
        case .needsInput: return warmAccent
        case .error: return Color(hex: "#E5675A")
        case .done: return Color(hex: "#5E9E6E")
        }
    }

    // Priority colors
    static func priority(_ p: Priority) -> Color {
        switch p {
        case .urgent: return Color(hex: "#D97757")
        case .high: return Color(hex: "#E5A04B")
        case .medium: return Color(hex: "#E0C44A")
        case .low: return Color(hex: "#7A7F87")
        case .none: return Color(hex: "#62666D")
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

/// Card-style panel background used throughout the app.
struct PanelBackground: ViewModifier {
    func body(content: Content) -> some View {
        content
            .background(Theme.panel)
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
