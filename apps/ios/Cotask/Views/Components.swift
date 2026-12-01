import SwiftUI

// MARK: - Avatar

/// The avatar of a person: the picture of the avatar URL when it loads,
/// else the initials of the name.
struct UserAvatar: View {
    let name: String
    let avatarUrl: String?
    var size: CGFloat = 24

    var body: some View {
        if let avatarUrl, let url = URL(string: avatarUrl), !avatarUrl.isEmpty {
            AsyncImage(url: url) { phase in
                if let image = phase.image {
                    image.resizable().scaledToFill()
                } else {
                    initialsView
                }
            }
            .frame(width: size, height: size)
            .clipShape(Circle())
        } else {
            initialsView
        }
    }

    private var initialsView: some View {
        ZStack {
            Circle().fill(Theme.accent.opacity(0.2))
            Text(Self.initials(of: name))
                .font(.system(size: size * 0.38, weight: .bold))
                .foregroundStyle(Theme.accent)
        }
        .frame(width: size, height: size)
    }

    static func initials(of source: String) -> String {
        let parts = source.split(separator: " ")
        if parts.count >= 2 {
            return String(parts[0].prefix(1) + parts[1].prefix(1)).uppercased()
        }
        return String(source.prefix(2)).uppercased()
    }
}

// MARK: - Status icon

/// Status glyph in the status color.
struct StatusIcon: View {
    let status: TaskStatus
    var size: CGFloat = 16

    var body: some View {
        Image(systemName: status.symbolName)
            .font(.system(size: size, weight: .medium))
            .foregroundStyle(Theme.status(status))
    }
}

// MARK: - Priority indicator

/// Compact bar-style priority indicator (Linear-style ascending bars).
struct PriorityIndicator: View {
    let priority: Priority

    var body: some View {
        switch priority {
        case .none:
            Image(systemName: "minus")
                .font(.system(size: 11, weight: .bold))
                .foregroundStyle(Theme.priority(.none))
                .frame(width: 14, height: 14)
        case .urgent:
            Image(systemName: "exclamationmark.square.fill")
                .font(.system(size: 13))
                .foregroundStyle(Theme.priority(.urgent))
                .frame(width: 14, height: 14)
        default:
            bars
        }
    }

    private var bars: some View {
        HStack(alignment: .bottom, spacing: 1.5) {
            ForEach(0..<3, id: \.self) { i in
                RoundedRectangle(cornerRadius: 1)
                    .fill(i < filledBars ? Theme.priority(priority) : Theme.priority(priority).opacity(0.25))
                    .frame(width: 3, height: barHeight(i))
            }
        }
        .frame(width: 14, height: 14, alignment: .bottom)
    }

    private var filledBars: Int {
        switch priority {
        case .low: return 1
        case .medium: return 2
        case .high: return 3
        default: return 0
        }
    }

    private func barHeight(_ index: Int) -> CGFloat {
        switch index {
        case 0: return 5
        case 1: return 9
        default: return 13
        }
    }
}

// MARK: - Label chip

struct LabelChip: View {
    let label: Label

    var body: some View {
        HStack(spacing: 4) {
            Circle()
                .fill(Theme.custom(label.color))
                .frame(width: 6, height: 6)
            Text(label.name)
                .font(.caption2)
                .foregroundStyle(Theme.textSecondary)
        }
        .padding(.horizontal, 6)
        .padding(.vertical, 2)
        .background(Theme.surface)
        .clipShape(Capsule())
        .overlay(Capsule().strokeBorder(Theme.border))
    }
}

// MARK: - Project dot

struct ProjectDot: View {
    let color: String
    var size: CGFloat = 10

    var body: some View {
        Circle()
            .fill(Theme.custom(color, fallback: Theme.accent))
            .frame(width: size, height: size)
    }
}

// MARK: - Empty / error states

struct EmptyStateView: View {
    let icon: String
    let title: String
    let message: String

    var body: some View {
        VStack(spacing: 12) {
            Image(systemName: icon)
                .font(.system(size: 36))
                .foregroundStyle(Theme.textSecondary)
            Text(title)
                .font(.headline)
                .foregroundStyle(Theme.textPrimary)
            Text(message)
                .font(.subheadline)
                .foregroundStyle(Theme.textSecondary)
                .multilineTextAlignment(.center)
        }
        .padding(32)
        .frame(maxWidth: .infinity)
    }
}

// MARK: - Inline error banner

struct ErrorBanner: View {
    let message: String
    var onDismiss: (() -> Void)?

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(Theme.warmAccent)
            Text(message)
                .font(.footnote)
                .foregroundStyle(Theme.textPrimary)
            Spacer()
            if let onDismiss {
                Button {
                    onDismiss()
                } label: {
                    Image(systemName: "xmark")
                        .font(.caption)
                        .foregroundStyle(Theme.textSecondary)
                }
            }
        }
        .padding(10)
        .background(Theme.panel)
        .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Theme.warmAccent.opacity(0.4)))
        .padding(.horizontal)
    }
}
