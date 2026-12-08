import SwiftUI

/// One entry of the activity of an issue. It shows what a person must know:
/// comments, deliveries, state changes and attention. A turn is one row; its
/// tool calls are in the detail of the turn.
struct RoomEventRow: View {
    let event: RoomEvent
    let meId: String?
    let store: RoomStore
    let onOpenTurn: (String) -> Void
    let onOpenFile: (String) -> Void

    private var p: [String: JSONValue] { event.payload }

    var body: some View {
        switch event.type {
        case "message":
            message
        case "run_started":
            DividerLine(text: (p.str("name").isEmpty ? p.str("workflow") : p.str("name")) + " started")
        case "run_finished":
            if p.str("status") != "completed" {
                Line(text: "\(p.str("workflow")) \(p.str("status"))" + suffix(": ", p.str("detail")),
                     time: event.createdAt, danger: p.str("status") == "failed")
            }
        case "state_changed":
            stateChanged
        case "workspace":
            Line(text: "Workspace ready" + suffix(" ", p.str("branch")), time: event.createdAt, icon: "folder")
        case "turn_started":
            turnRow
        case "turn_finished":
            if p.str("status") != "completed" {
                Line(text: "The turn of \(roleName(p.str("role"))) ended: \(p.str("status"))"
                     + suffix(" — ", p.str("reason")),
                     time: event.createdAt, danger: true)
            }
        case "delivery":
            DeliveryCard(event: event, role: store.role(p.str("role")))
        case "attachment":
            attachment
        case "pull_request":
            pullRequest
        case "subtask":
            Line(text: "Sub-task \(p.str("identifier")) " + (p.bool("created") ? "created" : "is \(p.str("state"))"),
                 time: event.createdAt)
        case "attention":
            HStack(alignment: .top, spacing: 8) {
                Image(systemName: "exclamationmark.triangle")
                    .foregroundStyle(Theme.warmAccent)
                Text(p.str("reason"))
                    .font(.footnote)
                    .foregroundStyle(Theme.textPrimary)
                Spacer(minLength: 0)
            }
            .padding(10)
            .background(Theme.warmAccent.opacity(0.08))
            .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Theme.warmAccent.opacity(0.4)))
        case "resolved":
            Line(text: "\(actor(p.str("by"), fallback: "A person")) chose: \(p.str("action"))", time: event.createdAt)
        case "input_requested":
            if !p.str("text").isEmpty {
                Quote(text: p.str("text"))
            }
        case "wakeup":
            Line(text: wakeupText, time: event.createdAt, icon: "alarm")
        case "exec":
            Line(text: "Step \(p.str("stepId")): \(p.str("outcome"))" + suffix(", ", p.str("detail")),
                 time: event.createdAt, icon: "terminal", danger: p.str("outcome") == "failure")
        default:
            EmptyView()
        }
    }

    // MARK: - Messages

    /// A comment of a person, of the owner or of an agent, as a card: who
    /// wrote it and how long ago, then the text.
    @ViewBuilder
    private var message: some View {
        let by = p.str("by")
        if by == ownerRole || by == "agent" {
            agentMessage(owner: by == ownerRole ? store.role(ownerRole) : nil)
        } else {
            let author = event.author
            CommentCard(time: event.createdAt) {
                UserAvatar(name: author?.name ?? "?", avatarUrl: nil, size: 26)
                Text(author == nil ? "A person" : (author?.id == meId ? "You" : author!.name))
                    .foregroundStyle(Theme.textPrimary)
            } content: {
                MarkdownText(content: p.str("text"), style: .body)
            }
        }
    }

    private func agentMessage(owner: RoomRole?) -> some View {
        let ask: String? = switch p.str("status") {
        case "waiting": "asks you"
        case "escalate": "needs you"
        default: nil
        }
        let color = RoleColor.color(owner != nil ? ownerRole : "agent")
        return CommentCard(time: event.createdAt) {
            ZStack {
                Circle().fill(color.opacity(0.18))
                Image(systemName: "sparkle")
                    .font(.system(size: 12, weight: .semibold))
                    .foregroundStyle(color)
            }
            .frame(width: 26, height: 26)
            Text(owner.map { $0.agentName.isEmpty ? "Owner" : $0.agentName } ?? "Agent")
                .foregroundStyle(Theme.textPrimary)
            if let owner, !owner.agentName.isEmpty {
                Text("Owner").font(.subheadline).foregroundStyle(Theme.textSecondary)
            }
            if let ask {
                Text(ask).font(.subheadline.weight(.medium)).foregroundStyle(Theme.warmAccent)
            }
        } content: {
            MarkdownText(content: p.str("text"), style: .body)
        }
    }

    // MARK: - Other events

    @ViewBuilder
    private var stateChanged: some View {
        let to = p.str("to")
        VStack(alignment: .leading, spacing: 6) {
            if !to.isEmpty {
                let by = p.str("by")
                let who: String = by == "user" ? "\(person) moved the issue" : (movedBy[by] ?? "Moved")
                Line(text: who + suffix(" from ", p.str("from")) + " → \(to)", time: event.createdAt)
            }
            if !p.str("comment").isEmpty {
                Quote(text: p.str("comment"))
            }
        }
    }

    private var turnRow: some View {
        let role = p.str("role")
        let attempt = p.int("attempt")
        let jobId = p.str("jobId")
        let live = store.isLive(jobId: jobId)
        return Button {
            onOpenTurn(jobId)
        } label: {
            HStack(spacing: 8) {
                Circle().fill(RoleColor.color(role)).frame(width: 6, height: 6)
                Text(roleName(role))
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(Theme.textPrimary)
                Text((store.role(role)?.agentName.isEmpty == false ? store.role(role)!.agentName : "agent")
                     + (attempt > 1 ? ", turn \(attempt)" : ""))
                    .font(.footnote)
                    .foregroundStyle(Theme.textSecondary)
                    .lineLimit(1)
                if live {
                    HStack(spacing: 4) {
                        Circle().fill(Theme.accent).frame(width: 6, height: 6)
                        Text("Working")
                    }
                    .font(.caption2)
                    .foregroundStyle(Theme.accent)
                }
                Spacer(minLength: 4)
                Time(event.createdAt)
                Image(systemName: "chevron.right")
                    .font(.caption2)
                    .foregroundStyle(Theme.textSecondary)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
            .overlay(
                RoundedRectangle(cornerRadius: 10)
                    .strokeBorder(Theme.border, style: StrokeStyle(lineWidth: 1, dash: [4]))
            )
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(jobId.isEmpty)
    }

    @ViewBuilder
    private var attachment: some View {
        let id = p.str("id")
        let gone = !store.files.contains { $0.id == id }
        VStack(alignment: .leading, spacing: 6) {
            Line(text: "\(actor(p.str("by"), fallback: "An agent")) added a file"
                 + (gone ? ": \(p.str("name")) (deleted)" : ""),
                 time: event.createdAt)
            if !gone, p.str("contentType").hasPrefix("image/") {
                Button {
                    onOpenFile(id)
                } label: {
                    AttachmentThumbnail(source: .attachment(id: id, name: p.str("name")), maxHeight: 220)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Image \(p.str("name"))")
            } else if !gone {
                Button {
                    onOpenFile(id)
                } label: {
                    HStack(spacing: 8) {
                        Image(systemName: fileIcon(p.str("contentType")))
                        Text(p.str("name")).lineLimit(1)
                        Text(ByteFormatting.string(p.int("size")))
                            .foregroundStyle(Theme.textSecondary)
                    }
                    .font(.footnote)
                    .foregroundStyle(Theme.textPrimary)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .panel()
                }
                .buttonStyle(.plain)
            }
        }
    }

    @ViewBuilder
    private var pullRequest: some View {
        let action = p.str("action")
        let number = "#\(p.int("number"))"
        let failed = p.strings("failedChecks")
        let text: String = switch action {
        case "checks_failed": "Checks failed on \(number)" + (failed.isEmpty ? "" : ": " + failed.joined(separator: ", "))
        case "checks_passed": "Checks passed on \(number)"
        default: "Pull request \(number) \(action)"
        }
        Line(text: text, time: event.createdAt, icon: "arrow.triangle.pull", danger: action == "checks_failed")
            .contentShape(Rectangle())
            .onTapGesture {
                if let url = URL(string: p.str("url")) { UIApplication.shared.open(url) }
            }
    }

    // MARK: - Words

    private var person: String {
        guard let author = event.author else { return "A person" }
        return author.id == meId ? "You" : author.name
    }

    private func actor(_ by: String, fallback: String) -> String {
        switch by {
        case "user": return person
        case "owner": return "The owner"
        case "agent": return "An agent"
        case "bot": return "The bot"
        default: return fallback
        }
    }

    private var wakeupText: String {
        let by = p.str("by")
        var text = "Wakeup"
        if !by.isEmpty { text += " set by " + actor(by, fallback: by).lowercased() }
        if by == "user" { text = "Wakeup set by \(person)" }
        if !p.str("instruction").isEmpty { text += ": " + p.str("instruction") }
        return text
    }

    private var movedBy: [String: String] {
        [
            "owner": "The owner moved the issue",
            "agent": "An agent moved the issue",
            "workflow": "The workflow moved the issue",
            "github": "A merged pull request moved the issue",
        ]
    }

    private func roleName(_ key: String) -> String {
        store.role(key)?.name ?? key
    }

    private func suffix(_ separator: String, _ value: String) -> String {
        value.isEmpty ? "" : separator + value
    }
}

// MARK: - Delivery

/// What a role handed over: the body of its delivery, with its verdict.
private struct DeliveryCard: View {
    let event: RoomEvent
    let role: RoomRole?

    var body: some View {
        let p = event.payload
        let verdict = p.str("verdict")
        let problems = p.strings("problems")
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 6) {
                Circle().fill(RoleColor.color(p.str("role"))).frame(width: 6, height: 6)
                Text(role?.name ?? p.str("role"))
                    .foregroundStyle(Theme.textPrimary)
                if let agent = role?.agentName, !agent.isEmpty {
                    Text(agent).foregroundStyle(Theme.textSecondary)
                }
                if !verdict.isEmpty {
                    Text(verdict == "changes" ? "sent back" : verdict)
                        .fontWeight(.medium)
                        .foregroundStyle(verdictColor(verdict))
                }
                Spacer(minLength: 4)
                Time(event.createdAt)
            }
            .font(.caption)
            .padding(.horizontal, 12)
            .padding(.vertical, 8)
            Divider().overlay(Theme.border)
            MarkdownText(content: p.str("body"))
                .padding(12)
            if !problems.isEmpty {
                Divider().overlay(Theme.border)
                Text("Incomplete: " + problems.joined(separator: "; "))
                    .font(.caption)
                    .foregroundStyle(Theme.warmAccent)
                    .padding(12)
            }
        }
        .panel()
    }

    private func verdictColor(_ verdict: String) -> Color {
        if ["done", "clean", "merged", "spec", "success"].contains(verdict) { return Theme.status(.done) }
        if ["blocked", "incomplete"].contains(verdict) { return Theme.danger }
        return Theme.status(.inProgress)
    }
}

// MARK: - Pieces

private struct Line: View {
    let text: String
    var time: String?
    var icon: String?
    var danger = false

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: icon ?? "circle")
                .font(.system(size: icon == nil ? 9 : 12, weight: .semibold))
                .foregroundStyle(danger ? Theme.danger : Theme.textSecondary)
                .frame(width: 22)
            VStack(alignment: .leading, spacing: 3) {
                Text(text)
                    .font(.subheadline)
                    .foregroundStyle(danger ? Theme.danger : Theme.textPrimary)
                if let time {
                    Text(TimeFormatting.full(time))
                        .font(.footnote)
                        .foregroundStyle(Theme.textSecondary)
                }
            }
            Spacer(minLength: 0)
        }
    }
}

private struct Quote: View {
    let text: String
    var body: some View {
        MarkdownView(content: text, style: .footnote)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(10)
            .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(Theme.border))
    }
}

private struct DividerLine: View {
    let text: String
    var body: some View {
        HStack(spacing: 10) {
            Rectangle().fill(Theme.border).frame(height: 1)
            Text(text.uppercased())
                .font(.caption2.weight(.semibold))
                .foregroundStyle(Theme.textSecondary)
                .lineLimit(1)
                .fixedSize()
            Rectangle().fill(Theme.border).frame(height: 1)
        }
        .padding(.top, 4)
    }
}

private struct Time: View {
    let value: String
    init(_ value: String) { self.value = value }
    var body: some View {
        Text(TimeFormatting.short(value))
            .font(.caption2)
            .foregroundStyle(Theme.textSecondary.opacity(0.8))
    }
}

/// A comment as a card: the writer and the time since on top, then the text.
private struct CommentCard<Head: View, Content: View>: View {
    let time: String
    @ViewBuilder let head: Head
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                head
                Text("· " + (DateFormatting.relative(from: time) ?? TimeFormatting.short(time)))
                    .font(.subheadline)
                    .foregroundStyle(Theme.textSecondary)
                    .lineLimit(1)
            }
            .font(.headline)
            .lineLimit(1)
            content
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.softCard, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
    }
}
