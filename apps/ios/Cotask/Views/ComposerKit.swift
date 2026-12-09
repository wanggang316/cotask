import SwiftUI

// The parts of a sheet that creates or edits a thing, laid out like a note:
// a round close button, a capsule in the middle and a round submit arrow at
// the top; a large title and a body; and the fields of the thing as pills
// above the keyboard. The sizes and colors follow the new issue sheet.

// MARK: - Header

/// A round button of the header of a sheet.
struct ComposerCircleButton: View {
    let systemImage: String
    var filled = false
    var busy = false
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Group {
                if busy {
                    ProgressView().tint(filled ? .white : Theme.textSecondary)
                } else {
                    Image(systemName: systemImage)
                        .font(.system(size: 17, weight: .semibold))
                }
            }
            .foregroundStyle(filled ? Color.white : Theme.textPrimary)
            .frame(width: 44, height: 44)
            .background(filled ? Theme.accent : Theme.panel, in: Circle())
            .overlay(Circle().strokeBorder(filled ? Color.clear : Theme.border))
        }
    }
}

/// The capsule in the middle of the header: a title, or a menu of the place
/// the thing goes to.
struct ComposerCapsule<Icon: View>: View {
    let text: String
    var active = true
    @ViewBuilder var icon: () -> Icon

    var body: some View {
        HStack(spacing: 8) {
            icon()
            Text(text).lineLimit(1)
        }
        .font(.system(size: 16, weight: .semibold))
        .foregroundStyle(active ? Theme.textPrimary : Theme.textSecondary)
        .padding(.horizontal, 16)
        .frame(height: 44)
        .background(Theme.panel, in: Capsule())
        .overlay(Capsule().strokeBorder(Theme.border))
    }
}

extension ComposerCapsule where Icon == EmptyView {
    init(_ text: String, active: Bool = true) {
        self.init(text: text, active: active) { EmptyView() }
    }
}

/// Close on the left, the center in the middle, submit on the right. The
/// submit button fills with the accent once the sheet can be submitted.
struct ComposerHeader<Center: View>: View {
    var closeLabel = "Close"
    var submitIcon = "arrow.up"
    var submitLabel = "Submit"
    /// Nil hides the submit button, as in a sheet that only reads.
    var canSubmit: Bool?
    var submitting = false
    let onClose: () -> Void
    var onSubmit: () -> Void = {}
    @ViewBuilder var center: () -> Center

    var body: some View {
        ZStack {
            center()
                .padding(.horizontal, 56)
            HStack {
                ComposerCircleButton(systemImage: "xmark", action: onClose)
                    .accessibilityLabel(closeLabel)
                Spacer()
                if let canSubmit {
                    let on = canSubmit || submitting
                    Button(action: onSubmit) {
                        Group {
                            if submitting {
                                ProgressView().tint(.white)
                            } else {
                                Image(systemName: submitIcon)
                                    .font(.system(size: 18, weight: .semibold))
                            }
                        }
                        .foregroundStyle(on ? Color.white : Theme.textSecondary.opacity(0.6))
                        .frame(width: 44, height: 44)
                        .background(on ? Theme.accent : Theme.panel, in: Circle())
                        .overlay(Circle().strokeBorder(on ? Color.clear : Theme.border))
                    }
                    .disabled(!canSubmit || submitting)
                    .accessibilityLabel(submitLabel)
                }
            }
        }
        .padding(.horizontal, 16)
        .padding(.top, 16)
        .padding(.bottom, 12)
    }
}

// MARK: - Title and body

/// The large one-line title of a sheet. Return moves to the next field.
struct ComposerTitleField: View {
    let prompt: String
    @Binding var text: String
    var onReturn: () -> Void = {}

    var body: some View {
        TextField("", text: $text, prompt: Text(prompt).foregroundColor(Theme.textSecondary.opacity(0.6)), axis: .vertical)
            .font(.system(size: 26, weight: .semibold))
            .foregroundStyle(Theme.textPrimary)
            .onChange(of: text) { _, value in
                guard value.contains("\n") else { return }
                text = value.replacingOccurrences(of: "\n", with: "")
                onReturn()
            }
    }
}

/// The body text of a sheet, under the title.
struct ComposerBodyField: View {
    let prompt: String
    @Binding var text: String
    var minLines = 4
    var monospaced = false

    var body: some View {
        TextField("", text: $text, prompt: Text(prompt).foregroundColor(Theme.textSecondary.opacity(0.6)), axis: .vertical)
            .font(monospaced ? .callout.monospaced() : .body)
            .lineLimit(minLines...)
            .foregroundStyle(Theme.textPrimary)
            .autocorrectionDisabled(monospaced)
            .textInputAutocapitalization(monospaced ? .never : .sentences)
    }
}

/// A smaller line under the title, such as a short summary.
struct ComposerSubtitleField: View {
    let prompt: String
    @Binding var text: String

    var body: some View {
        TextField("", text: $text, prompt: Text(prompt).foregroundColor(Theme.textSecondary.opacity(0.6)), axis: .vertical)
            .font(.system(size: 17))
            .lineLimit(1...3)
            .foregroundStyle(Theme.textSecondary)
    }
}

/// A quiet note in a sheet, such as why a field cannot change.
struct ComposerNote: View {
    let text: String
    var icon = "info.circle"

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Image(systemName: icon)
            Text(text)
        }
        .font(.footnote)
        .foregroundStyle(Theme.textSecondary)
    }
}

// MARK: - Pills

/// A field of the thing as a pill: its icon and its value, or its name in
/// the secondary color while it is not set.
struct PropertyPill<Icon: View>: View {
    let text: String
    var active = true
    var tint: Color?
    @ViewBuilder var icon: () -> Icon

    var body: some View {
        HStack(spacing: 6) {
            icon()
            Text(text).lineLimit(1)
        }
        .font(.system(size: 15, weight: .medium))
        .foregroundStyle(tint ?? (active ? Theme.textPrimary : Theme.textSecondary))
        .padding(.horizontal, 14)
        .frame(height: 38)
        .background(Theme.panel, in: Capsule())
        .overlay(Capsule().strokeBorder(Theme.border))
    }
}

extension PropertyPill where Icon == AnyView {
    /// A pill with an SF Symbol.
    init(_ text: String, systemImage: String, active: Bool = true, tint: Color? = nil) {
        self.init(text: text, active: active, tint: tint) { AnyView(Image(systemName: systemImage)) }
    }
}

/// A row of pills that scrolls sideways.
struct PillBar<Content: View>: View {
    @ViewBuilder var content: () -> Content

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                content()
            }
            .padding(.horizontal, 16)
        }
    }
}

/// A pill whose value is typed: a tap asks for it in an alert.
struct TextPill: View {
    let title: String
    let systemImage: String
    let placeholder: String
    @Binding var text: String
    var message: String?
    var autocapitalization: TextInputAutocapitalization = .never
    /// Cleans what was typed, such as a key in capitals.
    var transform: (String) -> String = { $0.trimmingCharacters(in: .whitespacesAndNewlines) }

    @State private var asking = false
    @State private var draft = ""

    var body: some View {
        Button {
            draft = text
            asking = true
        } label: {
            PropertyPill(text.isEmpty ? title : text, systemImage: systemImage, active: !text.isEmpty)
        }
        .alert(title, isPresented: $asking) {
            TextField(placeholder, text: $draft)
                .textInputAutocapitalization(autocapitalization)
                .autocorrectionDisabled()
            Button("Cancel", role: .cancel) {}
            if !text.isEmpty {
                Button("Clear", role: .destructive) { text = "" }
            }
            Button("Done") { text = transform(draft) }
        } message: {
            if let message { Text(message) }
        }
    }
}

// MARK: - Cards

/// A card of rows under the body, for settings that are not one value, such
/// as a time of a schedule.
struct ComposerCard<Content: View>: View {
    var title: String?
    @ViewBuilder var content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let title {
                Text(title)
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(Theme.textSecondary)
                    .padding(.horizontal, 4)
            }
            VStack(alignment: .leading, spacing: 0) {
                content()
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 4)
            .panel()
        }
    }
}

/// One row of a card: a name on the left, a control on the right.
struct ComposerRow<Control: View>: View {
    let title: String
    var systemImage: String?
    var divider = true
    @ViewBuilder var control: () -> Control

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                if let systemImage {
                    Image(systemName: systemImage)
                        .foregroundStyle(Theme.textSecondary)
                        .frame(width: 20)
                }
                Text(title).foregroundStyle(Theme.textPrimary)
                Spacer(minLength: 8)
                control()
            }
            .font(.callout)
            .frame(minHeight: 44)
            if divider {
                Rectangle().fill(Theme.border).frame(height: 1)
            }
        }
    }
}

// MARK: - Sheet

/// A whole sheet: the header, a scrolling page with the title and body, and
/// the pills above the keyboard.
struct ComposerSheet<Center: View, Content: View, Bar: View>: View {
    var submitIcon = "arrow.up"
    var submitLabel = "Submit"
    var canSubmit: Bool?
    var submitting = false
    let onClose: () -> Void
    var onSubmit: () -> Void = {}
    @ViewBuilder var center: () -> Center
    @ViewBuilder var content: () -> Content
    @ViewBuilder var bar: () -> Bar

    var body: some View {
        VStack(spacing: 0) {
            ComposerHeader(
                submitIcon: submitIcon,
                submitLabel: submitLabel,
                canSubmit: canSubmit,
                submitting: submitting,
                onClose: onClose,
                onSubmit: onSubmit,
                center: center
            )
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    content()
                }
                .padding(.horizontal, 20)
                .padding(.top, 8)
                .padding(.bottom, 24)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .scrollDismissesKeyboard(.interactively)
        }
        .safeAreaInset(edge: .bottom) {
            if ObjectIdentifier(Bar.self) != ObjectIdentifier(EmptyView.self) {
                bar()
                    .padding(.vertical, 10)
                    .frame(maxWidth: .infinity)
                    .background(Theme.background)
            }
        }
        .background(Theme.background.ignoresSafeArea())
        .presentationDragIndicator(.hidden)
        .presentationCornerRadius(28)
        .presentationBackground(Theme.background)
    }
}

extension ComposerSheet where Bar == EmptyView {
    init(
        submitIcon: String = "arrow.up",
        submitLabel: String = "Submit",
        canSubmit: Bool?,
        submitting: Bool = false,
        onClose: @escaping () -> Void,
        onSubmit: @escaping () -> Void = {},
        @ViewBuilder center: @escaping () -> Center,
        @ViewBuilder content: @escaping () -> Content
    ) {
        self.init(
            submitIcon: submitIcon, submitLabel: submitLabel, canSubmit: canSubmit, submitting: submitting,
            onClose: onClose, onSubmit: onSubmit, center: center, content: content, bar: { EmptyView() }
        )
    }
}

// MARK: - Settings sheet

/// The header of the sheets, over a form of settings, for a sheet with many
/// settings such as a schedule or the keys of a bot.
struct FormSheet<Content: View>: View {
    let title: String
    var submitIcon = "checkmark"
    var submitLabel = "Save"
    var canSubmit: Bool?
    var submitting = false
    let onClose: () -> Void
    var onSubmit: () -> Void = {}
    @ViewBuilder var content: () -> Content

    var body: some View {
        VStack(spacing: 0) {
            ComposerHeader(
                submitIcon: submitIcon,
                submitLabel: submitLabel,
                canSubmit: canSubmit,
                submitting: submitting,
                onClose: onClose,
                onSubmit: onSubmit
            ) {
                Text(title)
                    .font(.system(size: 17, weight: .semibold))
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1)
            }
            List {
                content()
            }
            .groupedListStyle()
            .scrollDismissesKeyboard(.interactively)
            .tint(Theme.accent)
        }
        .background(Theme.groupedBackground.ignoresSafeArea())
        .presentationDragIndicator(.hidden)
        .presentationCornerRadius(28)
        .presentationBackground(Theme.groupedBackground)
    }
}

// MARK: - Tab bar

extension View {
    /// Hides the tab bar on a page pushed from the root of a tab: only the
    /// root pages of the tabs show it.
    func hidesTabBar() -> some View {
        toolbar(.hidden, for: .tabBar)
    }
}

// MARK: - Pages with a message box at the bottom

/// The id of the end of a scrolling list of a page with a message box.
let scrollEndID = "end"

/// The end of a scrolling list: the place the scroll-to-end button scrolls to.
struct ScrollEndMarker: View {
    var body: some View {
        Color.clear
            .frame(height: 1)
            .id(scrollEndID)
    }
}

/// The name of the coordinate space of a scroll view whose end is observed.
private let scrollEndSpace = "scroll-end"

/// Where the bottom of the content of a scroll view is, in the scroll view.
private struct ScrollContentBottom: SwiftUI.PreferenceKey {
    static var defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) {
        value = max(value, nextValue())
    }
}

/// Whether the end of a scroll view is on screen. An object, not a state of
/// the page: only the scroll-to-end button reads it, so a change shows or
/// hides the button and does not lay out the page again. (A page that read
/// it laid out its lazy rows again, whose estimated height crossed the
/// threshold, which flipped it back: the page froze.)
@Observable
final class ScrollEndState {
    var atEnd = false
}

/// Tells whether the end of a scroll view is on screen. From iOS 18 the
/// scroll view says it (onScrollGeometryChange). Before, it compares where
/// the content ends with the height of the scroll view, with two thresholds,
/// and keeps its own copy of the answer so that it never reads the state it
/// writes.
private struct ScrollEndObserver: ViewModifier {
    let state: ScrollEndState
    @State private var height: CGFloat = 0
    @State private var last = false

    @ViewBuilder
    func body(content: Content) -> some View {
        if #available(iOS 18, *) {
            content.onScrollGeometryChange(for: Bool.self) { g in
                // The visible part of the content: containerSize already
                // leaves out the insets, so offset + size falls short.
                g.visibleRect.maxY >= g.contentSize.height - 60
            } action: { _, atEnd in
                state.atEnd = atEnd
            }
        } else {
            content
                .coordinateSpace(name: scrollEndSpace)
                .background(
                    GeometryReader { geometry in
                        Color.clear
                            .onAppear { height = geometry.size.height }
                            .onChange(of: geometry.size.height) { _, new in height = new }
                    }
                )
                .onPreferenceChange(ScrollContentBottom.self) { bottom in
                    guard height > 0 else { return }
                    let rest = bottom - height
                    let atEnd = last ? rest <= 160 : rest < 60
                    guard atEnd != last else { return }
                    last = atEnd
                    state.atEnd = atEnd
                }
        }
    }
}

extension View {
    /// On the content of a scroll view (its stack): reports where it ends,
    /// for `observesScrollEnd` on the scroll view before iOS 18.
    @ViewBuilder
    func reportsScrollEnd() -> some View {
        if #available(iOS 18, *) {
            self
        } else {
            background(
                GeometryReader { geometry in
                    Color.clear.preference(
                        key: ScrollContentBottom.self,
                        value: geometry.frame(in: .named(scrollEndSpace)).maxY
                    )
                }
            )
        }
    }

    /// On a scroll view whose content reports its end: keeps `state` up to
    /// date with whether the end of the content is on screen.
    func observesScrollEnd(_ state: ScrollEndState) -> some View {
        modifier(ScrollEndObserver(state: state))
    }
}

/// The place of the scroll-to-end button: the only view that reads whether
/// the end is on screen.
private struct ScrollToEndHost: View {
    let state: ScrollEndState
    let enabled: Bool
    let proxy: ScrollViewProxy

    var body: some View {
        let show = enabled && !state.atEnd
        ZStack {
            if show {
                ScrollToEndButton {
                    withAnimation(.snappy) { proxy.scrollTo(scrollEndID, anchor: .bottom) }
                }
                .padding(.trailing, 21)
                .padding(.bottom, 10)
                .transition(.opacity.combined(with: .scale(scale: 0.8)))
            }
        }
        .animation(.snappy(duration: 0.2), value: show)
    }
}

/// A small round button with a down arrow, over the message box: it scrolls
/// a long page to its end.
struct ScrollToEndButton: View {
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            Image(systemName: "arrow.down")
                .font(.system(size: 15, weight: .semibold))
                .foregroundStyle(Theme.textPrimary)
                .frame(width: 38, height: 38)
                .background(.regularMaterial, in: Circle())
                .overlay(Circle().strokeBorder(Theme.border))
                .shadow(color: .black.opacity(0.1), radius: 8, y: 2)
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Scroll to the end")
    }
}

extension View {
    /// Shows the scroll-to-end button at the bottom right of a scroll view,
    /// above the send button, while `enabled` holds and the end is not on
    /// screen. It sits at the edge, where it covers the least of the content.
    /// Put it inside the ScrollViewReader.
    func scrollToEndButton(_ state: ScrollEndState, enabled: Bool, proxy: ScrollViewProxy) -> some View {
        overlay(alignment: .bottomTrailing) {
            ScrollToEndHost(state: state, enabled: enabled, proxy: proxy)
        }
    }

    /// A tap on the page, outside a field, hides the keyboard. Buttons and
    /// links still get their taps.
    func dismissesKeyboardOnTap() -> some View {
        simultaneousGesture(
            TapGesture().onEnded {
                UIApplication.shared.sendAction(
                    #selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil
                )
            }
        )
    }

    /// The backdrop of a message box that floats at the bottom of a page:
    /// the page is frosted behind the box and darkens toward the edge, so
    /// that the box stands out and the end of the page reads as an end.
    func composerBackdrop() -> some View {
        background(alignment: .bottom) {
            ZStack {
                Rectangle()
                    .fill(.ultraThinMaterial)
                    .mask(
                        LinearGradient(
                            stops: [
                                .init(color: .clear, location: 0),
                                .init(color: .black.opacity(0.8), location: 0.4),
                                .init(color: .black, location: 1),
                            ],
                            startPoint: .top,
                            endPoint: .bottom
                        )
                    )
                LinearGradient(
                    stops: [
                        .init(color: Theme.composerShade.opacity(0), location: 0),
                        .init(color: Theme.composerShade.opacity(0.55), location: 0.55),
                        .init(color: Theme.composerShade.opacity(0.9), location: 1),
                    ],
                    startPoint: .top,
                    endPoint: .bottom
                )
            }
            .ignoresSafeArea(edges: .bottom)
            .allowsHitTesting(false)
        }
    }

    /// The frosted capsule of a message box: material, a tint of the panel,
    /// a hairline and a soft shadow. The buttons of the box sit inside it.
    func composerCapsule(cornerRadius: CGFloat = ComposerBar.radius) -> some View {
        background {
            let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
            shape
                .fill(.ultraThinMaterial)
                .overlay(shape.fill(Theme.composerFill))
                .overlay(shape.strokeBorder(Theme.composerStroke, lineWidth: 1))
                .shadow(color: .black.opacity(0.18), radius: 14, y: 4)
        }
    }
}

// MARK: - Message box

/// The sizes of the message box at the bottom of the issue, chat and channel
/// pages: one frosted capsule with a round attach button on the left, the
/// field, and a round send button on the right. Both buttons are the same
/// size and sit on the last line of the text, so their icons line up.
enum ComposerBar {
    /// The diameter of a button in the box.
    static let button: CGFloat = 40
    /// The space between the edge of the capsule and its buttons.
    static let inset: CGFloat = 6
    static var radius: CGFloat { (button + inset * 2) / 2 }
    /// The size of the icons of the buttons.
    static let iconSize: CGFloat = 17
}

/// A round button inside the message box. Filled with the accent, it is the
/// send button that can send; otherwise it is a quiet tint of the text.
struct ComposerBarIcon: View {
    let systemImage: String
    var filled = false
    var enabled = true
    var busy = false
    var fill: Color? = nil

    var body: some View {
        Group {
            if busy {
                ProgressView().tint(filled ? .white : Theme.textSecondary)
            } else {
                Image(systemName: systemImage)
                    .font(.system(size: ComposerBar.iconSize, weight: .semibold))
                    .foregroundStyle(filled ? Color.white : enabled ? Theme.textPrimary : Theme.textSecondary.opacity(0.6))
            }
        }
        .frame(width: ComposerBar.button, height: ComposerBar.button)
        .background(fill ?? (filled ? Theme.accent : Theme.textPrimary.opacity(0.08)), in: Circle())
        .contentShape(Circle())
    }
}

/// The field of the message box, padded so that one line of text is as high
/// as the buttons beside it.
struct ComposerBarField: View {
    let placeholder: String
    @Binding var text: String
    var focused: FocusState<Bool>.Binding
    var lines: ClosedRange<Int> = 1...6

    var body: some View {
        TextField(placeholder, text: $text, axis: .vertical)
            .lineLimit(lines)
            .textFieldStyle(.plain)
            .font(.body)
            .foregroundStyle(Theme.textPrimary)
            .focused(focused)
            .padding(.vertical, 9)
            .frame(minHeight: ComposerBar.button)
    }
}
