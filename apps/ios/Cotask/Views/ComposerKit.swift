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
            Form {
                content()
                    .listRowBackground(Theme.groupedRow)
            }
            .scrollContentBackground(.hidden)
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
