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

    // Issue detail: the card that holds the properties and the comments, and
    // the fill of a property chip on it.
    static let softCard = Color(light: Color(hex: "#F4F4F6"), dark: Color(hex: "#1C1C1E"))
    static let chipFill = Color(light: Color(hex: "#E8E8EC"), dark: Color(hex: "#2A2A2D"))

    // The message box at the bottom of a page: a frosted capsule, and the
    // shade that the page darkens to under it.
    static let composerFill = Color(light: Color.white.opacity(0.62), dark: Color(hex: "#2C2C2E").opacity(0.55))
    static let composerStroke = Color(light: Color.black.opacity(0.08), dark: Color.white.opacity(0.10))
    static let composerShade = Color(light: Color(hex: "#ECECEF"), dark: Color(hex: "#000000"))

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
        case .waiting: return Color(hex: "#8A92A3")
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

// MARK: - Grouped lists

/// The corner radius of the groups of a grouped list, and of the cards that
/// sit with them. Smaller than the radius of the iOS 26 system lists, which
/// reads as a capsule.
enum GroupedMetrics {
    static let cornerRadius: CGFloat = 12
    /// The space between the edge of the screen and a group.
    static let inset: CGFloat = 16
    /// The space between the edge of a group and its content.
    static let padding: CGFloat = 16
}

extension View {
    /// The look of a grouped list or form: groups with the corner radius of
    /// the app on the grouped page colour of the theme. The list draws no
    /// groups of its own (`.grouped` style, edge to edge); each
    /// `GroupSection` draws its rows as one rounded group.
    func groupedListStyle() -> some View {
        self
            .listStyle(.grouped)
            .scrollContentBackground(.hidden)
            .background(Theme.groupedBackground.ignoresSafeArea())
            .environment(\.defaultMinListRowHeight, 44)
            .listSectionSpacing(24)
    }
}

/// Where a row sits in its group: it decides which corners are round and
/// whether a separator follows it.
enum GroupRowPosition {
    case single, first, middle, last

    init(index: Int, count: Int) {
        if count <= 1 { self = .single }
        else if index == 0 { self = .first }
        else if index == count - 1 { self = .last }
        else { self = .middle }
    }

    var roundsTop: Bool { self == .single || self == .first }
    var roundsBottom: Bool { self == .single || self == .last }
    var hasSeparator: Bool { self == .first || self == .middle }
}

/// The background of one row of a group: the row colour, inset from the edges
/// of the screen, round at the top of the group and at its bottom, with a
/// separator under every row but the last.
struct GroupRowBackground: View {
    let position: GroupRowPosition
    @Environment(\.displayScale) private var displayScale

    var body: some View {
        let r = GroupedMetrics.cornerRadius
        UnevenRoundedRectangle(
            topLeadingRadius: position.roundsTop ? r : 0,
            bottomLeadingRadius: position.roundsBottom ? r : 0,
            bottomTrailingRadius: position.roundsBottom ? r : 0,
            topTrailingRadius: position.roundsTop ? r : 0,
            style: .continuous
        )
        .fill(Theme.groupedRow)
        .overlay(alignment: .bottom) {
            if position.hasSeparator {
                Rectangle()
                    .fill(Theme.border)
                    .frame(height: 1 / displayScale)
                    .padding(.leading, GroupedMetrics.padding)
            }
        }
        .padding(.horizontal, GroupedMetrics.inset)
    }
}

/// A section of a grouped list drawn as one group with the corner radius of
/// the app. Use it in place of `Section` in a list with `.groupedListStyle()`.
/// It finds the rows itself (through ForEach and if), so the rows need no
/// position of their own.
struct GroupSection<Content: View, Header: View, Footer: View>: View {
    private let content: Content
    private let header: Header
    private let footer: Footer

    init(@ViewBuilder content: () -> Content, @ViewBuilder header: () -> Header, @ViewBuilder footer: () -> Footer) {
        self.content = content()
        self.header = header()
        self.footer = footer()
    }

    var body: some View {
        Section {
            _VariadicView.Tree(GroupRows()) { content }
        } header: {
            header
                .padding(.horizontal, GroupedMetrics.padding)
        } footer: {
            footer
                .padding(.horizontal, GroupedMetrics.padding)
        }
    }
}

extension GroupSection where Header == EmptyView, Footer == EmptyView {
    init(@ViewBuilder content: () -> Content) {
        self.init(content: content, header: { EmptyView() }, footer: { EmptyView() })
    }
}

extension GroupSection where Footer == EmptyView {
    init(@ViewBuilder content: () -> Content, @ViewBuilder header: () -> Header) {
        self.init(content: content, header: header, footer: { EmptyView() })
    }
}

extension GroupSection where Header == EmptyView {
    init(@ViewBuilder content: () -> Content, @ViewBuilder footer: () -> Footer) {
        self.init(content: content, header: { EmptyView() }, footer: footer)
    }
}

extension GroupSection where Header == Text, Footer == EmptyView {
    init<S: StringProtocol>(_ title: S, @ViewBuilder content: () -> Content) {
        self.init(content: content, header: { Text(title) }, footer: { EmptyView() })
    }
}

/// Gives each row of a group its background and insets.
private struct GroupRows: _VariadicView_MultiViewRoot {
    func body(children: _VariadicView.Children) -> some View {
        let count = children.count
        ForEach(Array(children.enumerated()), id: \.element.id) { index, child in
            child
                .listRowInsets(EdgeInsets(
                    top: 10,
                    leading: GroupedMetrics.inset + GroupedMetrics.padding,
                    bottom: 10,
                    trailing: GroupedMetrics.inset + GroupedMetrics.padding
                ))
                .listRowSeparator(.hidden)
                .listRowBackground(GroupRowBackground(position: GroupRowPosition(index: index, count: count)))
        }
    }
}

