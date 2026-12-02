import GoogleSignInSwift
import SwiftUI

/// Login / first-run register screen.
struct AuthView: View {
    enum Mode { case login, register }

    @Environment(AppStore.self) private var store
    let mode: Mode

    @State private var email = ""
    @State private var password = ""
    @State private var name = ""
    @FocusState private var focus: Field?

    private enum Field { case name, email, password }

    var body: some View {
        ScrollView {
            VStack(spacing: 24) {
                header

                VStack(spacing: 12) {
                    if mode == .register {
                        field(
                            title: "Name",
                            text: $name,
                            placeholder: "Ada Lovelace",
                            content: .name
                        )
                        .focused($focus, equals: .name)
                    }

                    field(
                        title: "Email",
                        text: $email,
                        placeholder: "you@example.com",
                        content: .emailAddress,
                        keyboard: .emailAddress
                    )
                    .focused($focus, equals: .email)

                    secureField(
                        title: "Password",
                        text: $password,
                        placeholder: mode == .register ? "At least 6 characters" : "••••••••"
                    )
                    .focused($focus, equals: .password)
                }

                if let error = store.authError {
                    Text(error)
                        .font(.footnote)
                        .foregroundStyle(Theme.warmAccent)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }

                submitButton

                if store.googleEnabled {
                    googleButton
                }

                if mode == .register {
                    Text("This is the first account on this instance and becomes the owner.")
                        .font(.caption)
                        .foregroundStyle(Theme.textSecondary)
                        .multilineTextAlignment(.center)
                }
            }
            .padding(24)
            .frame(maxWidth: 480)
            .frame(maxWidth: .infinity)
        }
        .background(Theme.background)
        .scrollDismissesKeyboard(.interactively)
        .task { await store.loadGoogleConfig() }
    }

    private var googleButton: some View {
        VStack(spacing: 12) {
            HStack(spacing: 12) {
                Rectangle().fill(Theme.border).frame(height: 1)
                Text("or")
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
                Rectangle().fill(Theme.border).frame(height: 1)
            }
            GoogleSignInButton(scheme: .dark, style: .wide, state: store.isSubmitting ? .disabled : .normal) {
                focus = nil
                _Concurrency.Task { await store.signInWithGoogle() }
            }
            .accessibilityLabel("Sign in with Google")
        }
    }

    private var header: some View {
        VStack(spacing: 10) {
            Image("LogoMark")
                .resizable()
                .frame(width: 64, height: 64)
                .accessibilityHidden(true)
            Text("Cotask")
                .font(.largeTitle.bold())
                .foregroundStyle(Theme.textPrimary)
            Text(mode == .login ? "Sign in to your workspace" : "Create your workspace")
                .font(.subheadline)
                .foregroundStyle(Theme.textSecondary)
        }
        .padding(.top, 48)
        .padding(.bottom, 8)
    }

    private var submitButton: some View {
        Button {
            submit()
        } label: {
            HStack {
                if store.isSubmitting {
                    ProgressView().tint(.white)
                } else {
                    Text(mode == .login ? "Sign in" : "Create account")
                        .font(.headline)
                }
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 14)
            .background(canSubmit ? Theme.accent : Theme.accent.opacity(0.4))
            .foregroundStyle(.white)
            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
        }
        .disabled(!canSubmit || store.isSubmitting)
    }

    private var canSubmit: Bool {
        let emailOK = email.contains("@") && email.count >= 3
        let passOK = password.count >= 6
        let nameOK = mode == .login || !name.trimmingCharacters(in: .whitespaces).isEmpty
        return emailOK && passOK && nameOK
    }

    private func submit() {
        focus = nil
        _Concurrency.Task {
            switch mode {
            case .login:
                await store.login(email: email, password: password)
            case .register:
                await store.register(email: email, password: password, name: name)
            }
        }
    }

    // MARK: - Field builders

    @ViewBuilder
    private func field(
        title: String,
        text: Binding<String>,
        placeholder: String,
        content: UITextContentType,
        keyboard: UIKeyboardType = .default
    ) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title)
                .font(.caption.weight(.medium))
                .foregroundStyle(Theme.textSecondary)
            TextField("", text: text, prompt: Text(placeholder).foregroundColor(Theme.textSecondary.opacity(0.6)))
                .textContentType(content)
                .keyboardType(keyboard)
                .textInputAutocapitalization(content == .name ? .words : .never)
                .autocorrectionDisabled()
                .foregroundStyle(Theme.textPrimary)
                .padding(12)
                .background(Theme.panel)
                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Theme.border))
        }
    }

    @ViewBuilder
    private func secureField(
        title: String,
        text: Binding<String>,
        placeholder: String
    ) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title)
                .font(.caption.weight(.medium))
                .foregroundStyle(Theme.textSecondary)
            SecureField("", text: text, prompt: Text(placeholder).foregroundColor(Theme.textSecondary.opacity(0.6)))
                .textContentType(mode == .register ? .newPassword : .password)
                .foregroundStyle(Theme.textPrimary)
                .padding(12)
                .background(Theme.panel)
                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Theme.border))
                .submitLabel(.go)
                .onSubmit { if canSubmit { submit() } }
        }
    }
}
