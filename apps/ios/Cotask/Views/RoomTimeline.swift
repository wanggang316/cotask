import SwiftUI

// MARK: - Style of the activity
//
// The activity of an issue has two kinds of rows, as in Linear:
//
// - A line, for what happened: a small icon in a 20pt column (the status
//   icon, the priority bars, an avatar, an agent mark), then one sentence in
//   footnote, the actor and the new value in the primary colour and the rest
//   in the secondary colour, then the time since. No background.
// - A card, for what someone wrote: a comment of a person, of the owner or of
//   an agent, and the delivery of a role. Soft fill, 12pt corners, 12pt
//   padding; a head with a 22pt avatar (a person) or agent mark (an agent),
//   the name in semibold, what it is in the secondary colour, and the time
//   since; then the text in subheadline.
//
// A pull request is a card of its own, a notice (attention) a tinted card.
// Every card of the page uses `ActivityStyle.radius`.

enum ActivityStyle {
    static let radius: CGFloat = 12
    static let padding: CGFloat = 12
    /// The width of the icon column of a line, and the indent of what
    /// belongs to a line, such as a quote.
    static let iconColumn: CGFloat = 20
    static let lineSpacing: CGFloat = 10
    static let avatar: CGFloat = 22
    static let lineAvatar: CGFloat = 18
    /// The size of the text of a comment.
    static let text: Font.TextStyle = .subheadline
}

/// Presentation model for passive room events that must be visible to humans
/// without waking automation (such as untrusted PR escalations and status mail).
struct PassiveRoomEventPresentation: Equatable {
    enum Kind: Equatable {
        case externalEscalation
        case mailStatus
    }

    let kind: Kind
    let title: String
    let body: String
}

extension RoomEvent {
    var passivePresentation: PassiveRoomEventPresentation? {
        switch type {
        case "external_escalation":
            let text = payload.str("text").trimmingCharacters(in: .whitespacesAndNewlines)
            return PassiveRoomEventPresentation(
                kind: .externalEscalation,
                title: "External escalation",
                body: text.isEmpty ? "Requires human review." : text
            )
        case "mail_status":
            let subject = payload.str("subject").trimmingCharacters(in: .whitespacesAndNewlines)
            let rawBody = payload.str("body").trimmingCharacters(in: .whitespacesAndNewlines)
            let fallbackText = payload.str("text").trimmingCharacters(in: .whitespacesAndNewlines)
            let title = subject.isEmpty ? "Status update" : "Status update: \(subject)"
            return PassiveRoomEventPresentation(
                kind: .mailStatus,
                title: title,
                body: rawBody.isEmpty ? fallbackText : rawBody
            )
        default:
            return nil
        }
    }
}

/// One entry of the activity of an issue. It shows what a person must know:
/// comments, deliveries, changes and attention. A turn is one line; its tool
/// calls are in the detail of the turn.
struct RoomEventRow: View {
    let event: RoomEvent
    let meId: String?
    let store: RoomStore
    /// The members of the team, for the avatars of the people.
    var users: [User] = []
    let onOpenTurn: (String) -> Void
    let onOpenFile: (String) -> Void

    private var p: [String: JSONValue] { event.payload }
    private var agent: (title: String, provider: String?) {
        event.agentDisplay(in: store.room?.roles ?? [])
    }

    var body: some View {
        switch event.type {
        case "message":
            message
        case "run_started":
            ActivityLine(time: event.createdAt) {
                LineSymbol("play.circle")
            } text: {
                strong(p.str("name").isEmpty ? p.str("workflow") : p.str("name")) + plain(" started")
            }
        case "run_finished":
            if p.str("status") != "completed" {
                ActivityLine(time: event.createdAt, danger: p.str("status") == "failed") {
                    LineSymbol("exclamationmark.circle", danger: p.str("status") == "failed")
                } text: {
                    strong(p.str("workflow")) + plain(" " + p.str("status") + suffix(": ", p.str("detail")))
                }
            }
        case "state_changed":
            stateChanged
        case "field_changed":
            fieldChanged
        case "workspace":
            ActivityLine(time: event.createdAt) {
                LineSymbol("folder")
            } text: {
                plain("Workspace ready") + (p.str("branch").isEmpty ? plain("") : plain(" on ") + code(p.str("branch")))
            }
        case "turn_started":
            turnLine
        case "turn_finished":
            if p.str("status") != "completed" {
                ActivityLine(time: event.createdAt, danger: true) {
                    AgentIconTile(provider: agent.provider, size: ActivityStyle.lineAvatar, circle: true)
                } text: {
                    strong(agent.title) + plain("’s turn ended: \(p.str("status"))" + suffix(" — ", p.str("reason")))
                }
            }
        case "delivery":
            DeliveryCard(event: event, agent: agent)
        case "attachment":
            attachment
        case "pull_request":
            if ["linked", "opened"].contains(p.str("action")) {
                PullRequestEventCard(payload: p, time: event.createdAt, current: currentPullRequest)
            } else {
                pullRequestLine
            }
        case "subtask":
            ActivityLine(time: event.createdAt) {
                LineSymbol("square.on.square")
            } text: {
                subtaskText
            }
        case "attention":
            AttentionCard(text: p.str("reason"))
        case "resolved":
            ActivityLine(time: event.createdAt) {
                LineSymbol("checkmark.circle")
            } text: {
                strong(actorName(p.str("by"), fallback: "A person")) + plain(" chose ") + strong(p.str("action"))
            }
        case "input_requested":
            if !p.str("text").isEmpty {
                Quote(text: p.str("text"))
            }
        case "wakeup":
            ActivityLine(time: event.createdAt) {
                LineSymbol("alarm")
            } text: {
                wakeupText
            }
        case "exec":
            ActivityLine(time: event.createdAt, danger: p.str("outcome") == "failure") {
                LineSymbol("terminal", danger: p.str("outcome") == "failure")
            } text: {
                plain("Step ") + strong(p.str("stepId")) + plain(": " + p.str("outcome") + suffix(", ", p.str("detail")))
            }
        case "external_escalation":
            if let passive = event.passivePresentation {
                VStack(alignment: .leading, spacing: 6) {
                    ActivityLine(time: event.createdAt) {
                        LineSymbol("exclamationmark.shield", danger: true)
                    } text: {
                        strong(passive.title) + plain(" (human review required)")
                    }
                    AttentionCard(text: passive.body)
                }
            }
        case "mail_status":
            if let passive = event.passivePresentation {
                ActivityCard(time: event.createdAt) {
                    Image(systemName: "envelope.fill")
                        .font(.system(size: 13, weight: .medium))
                        .foregroundStyle(Theme.textSecondary)
                        .frame(width: ActivityStyle.avatar, height: ActivityStyle.avatar)
                } name: {
                    Text(passive.title)
                } detail: {
                    Text("passive").foregroundStyle(Theme.textSecondary)
                } content: {
                    if !passive.body.isEmpty {
                        MarkdownText(content: passive.body, style: ActivityStyle.text)
                    }
                }
            }
        default:
            EmptyView()
        }
    }

    // MARK: - Comments

    /// A comment of a person, of the owner or of an agent, as a card.
    @ViewBuilder
    private var message: some View {
        let by = p.str("by")
        if by == ownerRole || by == "agent" || by == "bot" {
            ActivityCard(time: event.createdAt) {
                AgentIconTile(provider: agent.provider, size: ActivityStyle.avatar, circle: true)
            } name: {
                Text(agent.title)
            } detail: {
                switch p.str("status") {
                case "waiting": Text("asks you").foregroundStyle(Theme.warmAccent).fontWeight(.medium)
                case "escalate": Text("needs you").foregroundStyle(Theme.warmAccent).fontWeight(.medium)
                default: EmptyView()
                }
            } content: {
                MarkdownText(content: p.str("text"), style: ActivityStyle.text)
            }
        } else {
            let author = event.author
            ActivityCard(time: event.createdAt) {
                UserAvatar(name: author?.name ?? "?", avatarUrl: avatarURL(author?.id), size: ActivityStyle.avatar)
            } name: {
                Text(author == nil ? "A person" : (author?.id == meId ? "You" : author!.name))
            } detail: {
                EmptyView()
            } content: {
                MarkdownText(content: p.str("text"), style: ActivityStyle.text)
            }
        }
    }

    // MARK: - Changes

    /// A move between states, with the status icon of the new state.
    @ViewBuilder
    private var stateChanged: some View {
        let to = p.str("to")
        let from = p.str("from")
        VStack(alignment: .leading, spacing: 6) {
            if !to.isEmpty {
                ActivityLine(time: event.createdAt) {
                    StatusIcon(status: category(of: to), size: 14)
                } text: {
                    actor + plain(" moved the issue")
                        + (from.isEmpty ? plain("") : plain(" from ") + plain(from).foregroundColor(Theme.textPrimary))
                        + plain(" to ") + strong(to)
                }
            }
            if !p.str("comment").isEmpty {
                Quote(text: p.str("comment"))
            }
        }
    }

    /// A change of one field: priority, assignee, labels, project, due
    /// date, estimate, title, or the status of an issue without a project.
    @ViewBuilder
    private var fieldChanged: some View {
        let from = p["from"]?.text ?? ""
        let to = p["to"]?.text ?? ""
        switch p.str("field") {
        case "priority":
            let old = Priority(rawValue: p.int("from")) ?? .none
            let new = Priority(rawValue: p.int("to")) ?? .none
            ActivityLine(time: event.createdAt) {
                PriorityIndicator(priority: new)
            } text: {
                if new == .none {
                    actor + plain(" removed the priority")
                } else if old == .none {
                    actor + plain(" set the priority to ") + strong(new.title)
                } else {
                    actor + plain(" changed the priority from ") + plain(old.title).foregroundColor(Theme.textPrimary)
                        + plain(" to ") + strong(new.title)
                }
            }
        case "assignee":
            ActivityLine(time: event.createdAt) {
                if to.isEmpty {
                    LineSymbol("person.crop.circle.dashed")
                } else {
                    UserAvatar(name: to, avatarUrl: users.first { $0.name == to }?.avatarUrl, size: ActivityStyle.lineAvatar)
                }
            } text: {
                if to.isEmpty {
                    actor + plain(" unassigned ") + strong(from.isEmpty ? "the issue" : from)
                } else if event.author != nil, to == event.author?.name {
                    actor + plain(" self-assigned the issue")
                } else {
                    actor + plain(" assigned the issue to ") + strong(to)
                }
            }
        case "assigneeAgentId":
            ActivityLine(time: event.createdAt) {
                LineSymbol("cpu")
            } text: {
                if to.isEmpty {
                    actor + plain(" unassigned agent ") + strong(from.isEmpty ? "from the issue" : from)
                } else {
                    actor + plain(" assigned agent ") + strong(to)
                }
            }
        case "closeOnMerge":
            let label: String = switch p["to"] {
            case .bool(true): "Auto-close"
            case .bool(false): "Keep open"
            default: "Inherit"
            }
            ActivityLine(time: event.createdAt) {
                LineSymbol("arrow.triangle.merge")
            } text: {
                actor + plain(" set PR merge behavior to ") + strong(label)
            }
        case "labels":
            let added = p.strings("added")
            let removed = p.strings("removed")
            ActivityLine(time: event.createdAt) {
                LineSymbol("tag")
            } text: {
                labelsText(added: added, removed: removed)
            }
        case "project":
            ActivityLine(time: event.createdAt) {
                LineSymbol("square.stack")
            } text: {
                to.isEmpty
                    ? actor + plain(" removed the issue from ") + strong(from)
                    : actor + plain(" moved the issue to ") + strong(to)
            }
        case "dueDate":
            ActivityLine(time: event.createdAt) {
                LineSymbol("calendar")
            } text: {
                to.isEmpty
                    ? actor + plain(" removed the due date")
                    : actor + plain(" set the due date to ") + strong(DateFormatting.shortDate(from: to) ?? to)
            }
        case "estimate":
            ActivityLine(time: event.createdAt) {
                LineSymbol("gauge")
            } text: {
                to.isEmpty
                    ? actor + plain(" removed the estimate")
                    : actor + plain(" set the estimate to ") + strong(to)
            }
        case "title":
            ActivityLine(time: event.createdAt) {
                LineSymbol("pencil")
            } text: {
                actor + plain(" renamed the issue to ") + strong(to)
            }
        case "status":
            let new = TaskStatus(rawValue: to) ?? .backlog
            ActivityLine(time: event.createdAt) {
                StatusIcon(status: new, size: 14)
            } text: {
                actor + plain(" changed the status from ")
                    + plain(TaskStatus(rawValue: from)?.title ?? from).foregroundColor(Theme.textPrimary)
                    + plain(" to ") + strong(new.title)
            }
        default:
            EmptyView()
        }
    }

    /// A turn of a role: its agent mark, its name and agent, and whether it
    /// works now. A tap opens what the turn did.
    private var turnLine: some View {
        let attempt = p.int("attempt")
        let jobId = p.str("jobId")
        let live = store.isLive(jobId: jobId)
        return Button {
            onOpenTurn(jobId)
        } label: {
            ActivityLine(time: event.createdAt, chevron: !jobId.isEmpty) {
                AgentIconTile(provider: agent.provider, size: ActivityStyle.lineAvatar, circle: true)
            } text: {
                strong(agent.title)
                    + (live
                        ? plain(" is working").foregroundColor(Theme.accent)
                        : plain(attempt > 1 ? " took turn \(attempt)" : " took a turn"))
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(jobId.isEmpty)
    }

    @ViewBuilder
    private var attachment: some View {
        let id = p.str("id")
        let gone = !store.files.contains { $0.id == id }
        VStack(alignment: .leading, spacing: 8) {
            ActivityLine(time: event.createdAt) {
                LineSymbol("paperclip")
            } text: {
                strong(actorName(p.str("by"), fallback: "An agent")) + plain(" added a file")
                    + (gone ? plain(": \(p.str("name")) (deleted)") : plain(""))
            }
            if !gone, p.str("contentType").hasPrefix("image/") {
                Button {
                    onOpenFile(id)
                } label: {
                    AttachmentThumbnail(source: .attachment(id: id, name: p.str("name")), maxHeight: 220)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Image \(p.str("name"))")
                .padding(.leading, ActivityStyle.iconColumn + ActivityStyle.lineSpacing)
            } else if !gone {
                Button {
                    onOpenFile(id)
                } label: {
                    HStack(spacing: 8) {
                        Image(systemName: fileIcon(p.str("contentType")))
                            .foregroundStyle(Theme.textSecondary)
                        Text(p.str("name")).lineLimit(1)
                        Spacer(minLength: 4)
                        Text(ByteFormatting.string(p.int("size")))
                            .foregroundStyle(Theme.textSecondary)
                    }
                    .font(.footnote)
                    .foregroundStyle(Theme.textPrimary)
                    .padding(.horizontal, ActivityStyle.padding)
                    .padding(.vertical, 10)
                    .background(Theme.softCard, in: RoundedRectangle(cornerRadius: ActivityStyle.radius, style: .continuous))
                }
                .buttonStyle(.plain)
                .padding(.leading, ActivityStyle.iconColumn + ActivityStyle.lineSpacing)
            }
        }
    }

    /// What happened to a pull request after it was linked: one line, the
    /// state icon in its colour, the checks that failed.
    private var pullRequestLine: some View {
        let action = p.str("action")
        let failed = p.strings("failedChecks")
        let ref = shortRepo(p.str("repo")) + "#\(p.int("number"))"
        let (icon, color): (String, Color) = switch action {
        case "merged": ("GitMerge", GitHubColor.merged)
        case "closed": ("GitPullRequestClosed", GitHubColor.closed)
        case "checks_failed": ("GitCheckFailed", GitHubColor.closed)
        case "checks_passed": ("GitCheckPassed", GitHubColor.open)
        default: ("GitPullRequest", GitHubColor.open)
        }
        return ActivityLine(time: event.createdAt) {
            GitHubIcon(icon, color: color, size: 15)
        } text: {
            switch action {
            case "checks_failed":
                plain("Checks failed on ") + strong(ref)
                    + (failed.isEmpty ? plain("") : plain(": ") + plain(failed.joined(separator: ", ")).foregroundColor(GitHubColor.closed))
            case "checks_passed": plain("Checks passed on ") + strong(ref)
            case "merged": strong(ref) + plain(" was merged")
            case "closed": strong(ref) + plain(" was closed without a merge")
            default: strong(ref) + plain(" " + action.replacingOccurrences(of: "_", with: " "))
            }
        }
        .contentShape(Rectangle())
        .onTapGesture {
            if let url = URL(string: p.str("url")) { UIApplication.shared.open(url) }
        }
    }

    /// The pull request of this event as the issue knows it now.
    private var currentPullRequest: PullRequest? {
        store.task?.pullRequests.first {
            $0.number == p.int("number") && ($0.url == p.str("url") || $0.repo == p.str("repo"))
        }
    }

    // MARK: - Words

    private var subtaskText: Text {
        let id = strong(p.str("identifier"))
        if p.bool("created") { return plain("Sub-task ") + id + plain(" created") }
        return plain("Sub-task ") + id + plain(" is ") + strong(p.str("state"))
    }

    private func labelsText(added: [String], removed: [String]) -> Text {
        var text = actor
        if !added.isEmpty {
            text = text + plain(added.count == 1 ? " added the label " : " added the labels ")
            text = text + strong(added.joined(separator: ", "))
        }
        if !added.isEmpty, !removed.isEmpty { text = text + plain(" and") }
        if !removed.isEmpty {
            text = text + plain(removed.count == 1 ? " removed the label " : " removed the labels ")
            text = text + strong(removed.joined(separator: ", "))
        }
        return text
    }

    private func plain(_ s: String) -> Text { Text(s) }

    private func strong(_ s: String) -> Text {
        Text(s).fontWeight(.medium).foregroundColor(Theme.textPrimary)
    }

    private func code(_ s: String) -> Text {
        Text(s).font(.footnote.monospaced()).foregroundColor(Theme.textPrimary)
    }

    /// Who made the event, for the start of a line.
    private var actor: Text {
        strong(actorName(p.str("by"), fallback: "Someone"))
    }

    private var person: String {
        guard let author = event.author else { return "A person" }
        return author.id == meId ? "You" : author.name
    }

    private func actorName(_ by: String, fallback: String) -> String {
        if event.author != nil { return person }
        switch by {
        case "user": return person
        case ownerRole: return store.role(ownerRole)?.name.capitalizedFirst ?? "Owner"
        case "agent": return "An agent"
        case "bot": return "The bot"
        case "workflow": return "Workflow"
        case "github": return "GitHub"
        case "": return fallback
        default: return store.role(by)?.name.capitalizedFirst ?? by
        }
    }

    private func avatarURL(_ userId: String?) -> String? {
        guard let userId else { return nil }
        return users.first { $0.id == userId }?.avatarUrl
    }

    private var wakeupText: Text {
        let by = p.str("by")
        var text = plain("Wakeup")
        if !by.isEmpty || event.author != nil {
            text = text + plain(" set by ") + strong(actorName(by, fallback: by))
        }
        if !p.str("instruction").isEmpty { text = text + plain(": " + p.str("instruction")) }
        return text
    }

    /// The category of a state, by its name, for its icon.
    private func category(of state: String) -> TaskStatus {
        store.states.first { $0.name.caseInsensitiveCompare(state) == .orderedSame }?.category
            ?? TaskStatus.allCases.first { $0.title.caseInsensitiveCompare(state) == .orderedSame }
            ?? .inProgress
    }

    private func suffix(_ separator: String, _ value: String) -> String {
        value.isEmpty ? "" : separator + value
    }
}

extension String {
    /// The string with its first letter in upper case: "owner" → "Owner".
    var capitalizedFirst: String {
        guard let first else { return self }
        return first.uppercased() + dropFirst()
    }
}

// MARK: - Delivery

/// What a role handed over: the body of its delivery, with its verdict.
private struct DeliveryCard: View {
    let event: RoomEvent
    let agent: (title: String, provider: String?)

    var body: some View {
        let p = event.payload
        let verdict = p.str("verdict")
        let problems = p.strings("problems")
        ActivityCard(time: event.createdAt) {
            AgentIconTile(provider: agent.provider, size: ActivityStyle.avatar, circle: true)
        } name: {
            Text(agent.title)
        } detail: {
            if !verdict.isEmpty {
                VerdictPill(verdict: verdict)
            }
        } content: {
            MarkdownText(content: p.str("body"), style: ActivityStyle.text)
            if !problems.isEmpty {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Image(systemName: "exclamationmark.triangle.fill")
                    Text("Incomplete: " + problems.joined(separator: "; "))
                }
                .font(.footnote)
                .foregroundStyle(Theme.warmAccent)
            }
        }
    }
}

/// The verdict of a delivery, as a small tinted capsule.
private struct VerdictPill: View {
    let verdict: String

    var body: some View {
        let color = Self.color(verdict)
        Text(verdict == "changes" ? "Sent back" : verdict.capitalizedFirst)
            .font(.caption.weight(.medium))
            .foregroundStyle(color)
            .padding(.horizontal, 7)
            .padding(.vertical, 2)
            .background(color.opacity(0.14), in: Capsule())
    }

    static func color(_ verdict: String) -> Color {
        if ["done", "clean", "merged", "spec", "success"].contains(verdict) { return Theme.success }
        if ["blocked", "incomplete"].contains(verdict) { return Theme.danger }
        return Theme.status(.inProgress)
    }
}

// MARK: - Pull requests

/// A pull request linked to the issue, as a card like GitHub's: the icon of
/// its state, its title, repo#number and the time, and GitHub's state pill.
/// The state is the one the pull request has now, from the issue. A tap
/// opens it.
private struct PullRequestEventCard: View {
    let payload: [String: JSONValue]
    let time: String
    /// The pull request as the issue knows it now, for its state.
    let current: PullRequest?

    var body: some View {
        let repo = payload.str("repo")
        let url = URL(string: payload.str("url"))
        let state = current.map(GitHubState.init(pr:)) ?? .open
        Button {
            if let url { UIApplication.shared.open(url) }
        } label: {
            HStack(alignment: .top, spacing: 10) {
                GitHubIcon(state.icon, color: state.color)
                    .frame(width: ActivityStyle.iconColumn)
                    .padding(.top, 2)
                VStack(alignment: .leading, spacing: 3) {
                    Text(payload.str("title").isEmpty ? "Pull request #\(payload.int("number"))" : payload.str("title"))
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(Theme.textPrimary)
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)
                    Text(shortRepo(repo) + "#\(payload.int("number"))  ·  " + relative(time))
                        .font(.footnote)
                        .foregroundStyle(Theme.textSecondary)
                }
                Spacer(minLength: 6)
                GitHubStatePill(state: state)
            }
            .padding(ActivityStyle.padding)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Theme.softCard, in: RoundedRectangle(cornerRadius: ActivityStyle.radius, style: .continuous))
            .contentShape(RoundedRectangle(cornerRadius: ActivityStyle.radius))
        }
        .buttonStyle(.plain)
        .disabled(url == nil)
    }
}

/// The state of a pull request, with GitHub's icons (Octicons) and colours.
enum GitHubState {
    case open, draft, merged, closed

    init(pr: PullRequest) {
        switch pr.state {
        case .merged: self = .merged
        case .closed: self = .closed
        case .open: self = pr.draft ? .draft : .open
        }
    }

    var title: String {
        switch self {
        case .open: "Open"
        case .draft: "Draft"
        case .merged: "Merged"
        case .closed: "Closed"
        }
    }

    var icon: String {
        switch self {
        case .open: "GitPullRequest"
        case .draft: "GitPullRequestDraft"
        case .merged: "GitMerge"
        case .closed: "GitPullRequestClosed"
        }
    }

    /// The colour of the icon on the page (GitHub's fg colours).
    var color: Color {
        switch self {
        case .open: GitHubColor.open
        case .draft: GitHubColor.neutral
        case .merged: GitHubColor.merged
        case .closed: GitHubColor.closed
        }
    }

    /// The fill of the state pill (GitHub's emphasis colours).
    var fill: Color {
        switch self {
        case .open: Color(light: Color(hex: "#1F883D"), dark: Color(hex: "#238636"))
        case .draft: Color(light: Color(hex: "#6E7781"), dark: Color(hex: "#656C76"))
        case .merged: Color(light: Color(hex: "#8250DF"), dark: Color(hex: "#8957E5"))
        case .closed: Color(light: Color(hex: "#CF222E"), dark: Color(hex: "#DA3633"))
        }
    }
}

/// GitHub's colours for the icons of pull requests and checks.
enum GitHubColor {
    static let open = Color(light: Color(hex: "#1A7F37"), dark: Color(hex: "#3FB950"))
    static let merged = Color(light: Color(hex: "#8250DF"), dark: Color(hex: "#A371F7"))
    static let closed = Color(light: Color(hex: "#CF222E"), dark: Color(hex: "#F85149"))
    static let neutral = Color(light: Color(hex: "#59636E"), dark: Color(hex: "#9198A1"))
}

/// An Octicon of the app's assets, in a colour.
struct GitHubIcon: View {
    let name: String
    let color: Color
    var size: CGFloat = 16

    init(_ name: String, color: Color, size: CGFloat = 16) {
        self.name = name
        self.color = color
        self.size = size
    }

    var body: some View {
        Image(name)
            .resizable()
            .renderingMode(.template)
            .scaledToFit()
            .frame(width: size, height: size)
            .foregroundStyle(color)
            .accessibilityHidden(true)
    }
}

/// GitHub's state pill: the icon and the state in white on its colour.
struct GitHubStatePill: View {
    let state: GitHubState

    var body: some View {
        HStack(spacing: 4) {
            GitHubIcon(state.icon, color: .white, size: 12)
            Text(state.title)
                .font(.caption.weight(.semibold))
                .foregroundStyle(.white)
        }
        .lineLimit(1)
        .fixedSize()
        .padding(.horizontal, 8)
        .padding(.vertical, 3)
        .background(state.fill, in: Capsule())
    }
}

/// The name of a repository without its owner: "acme/app" → "app".
func shortRepo(_ repo: String) -> String {
    repo.split(separator: "/").last.map(String.init) ?? repo
}

// MARK: - Pieces

/// An SF Symbol as the icon of a line.
private struct LineSymbol: View {
    let name: String
    var danger = false
    init(_ name: String, danger: Bool = false) {
        self.name = name
        self.danger = danger
    }

    var body: some View {
        Image(systemName: name)
            .font(.system(size: 13, weight: .medium))
            .foregroundStyle(danger ? Theme.danger : Theme.textSecondary)
    }
}

/// A line of the activity: an icon, one sentence and the time since.
struct ActivityLine<Icon: View>: View {
    let time: String
    var danger = false
    var chevron = false
    let icon: Icon
    let text: Text

    init(time: String, danger: Bool = false, chevron: Bool = false,
         @ViewBuilder icon: () -> Icon, text: () -> Text) {
        self.time = time
        self.danger = danger
        self.chevron = chevron
        self.icon = icon()
        self.text = text()
    }

    var body: some View {
        HStack(alignment: .center, spacing: ActivityStyle.lineSpacing) {
            icon
                .frame(width: ActivityStyle.iconColumn, height: ActivityStyle.iconColumn)
            // The time keeps together; when the sentence fills the line,
            // it moves to the next one as a whole.
            (text + Text("\u{00A0}\u{00A0}·\u{00A0}\u{00A0}" + relative(time).replacingOccurrences(of: " ", with: "\u{00A0}"))
                .foregroundColor(Theme.textSecondary.opacity(0.75)))
                .font(.footnote)
                .foregroundStyle(danger ? Theme.danger : Theme.textSecondary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .fixedSize(horizontal: false, vertical: true)
            if chevron {
                Image(systemName: "chevron.right")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(Theme.textSecondary.opacity(0.6))
            }
        }
        .padding(.vertical, 2)
        .accessibilityElement(children: .combine)
        .accessibilityHint(TimeFormatting.full(time))
    }
}

/// A card of the activity: an avatar, a name, what it is and the time
/// since on top, then the content.
struct ActivityCard<Avatar: View, Name: View, Detail: View, Content: View>: View {
    let time: String
    @ViewBuilder let avatar: Avatar
    @ViewBuilder let name: Name
    @ViewBuilder let detail: Detail
    @ViewBuilder let content: Content

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                avatar
                name
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1)
                detail
                    .font(.footnote)
                // The time follows the name, as on a line of the activity, so
                // the eye finds it in one place on every row.
                Text("·  " + relative(time))
                    .font(.footnote)
                    .foregroundStyle(Theme.textSecondary.opacity(0.75))
                    .lineLimit(1)
                    .fixedSize()
                Spacer(minLength: 0)
            }
            content
        }
        .padding(ActivityStyle.padding)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.softCard, in: RoundedRectangle(cornerRadius: ActivityStyle.radius, style: .continuous))
    }
}

/// Something a person should look at, as a warm tinted card.
private struct AttentionCard: View {
    let text: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(Theme.warmAccent)
            MarkdownText(content: text, style: .footnote)
        }
        .font(.footnote)
        .padding(ActivityStyle.padding)
        .background(Theme.warmAccent.opacity(0.1), in: RoundedRectangle(cornerRadius: ActivityStyle.radius, style: .continuous))
    }
}

/// Words that belong to the line above, such as the comment of a move:
/// indented under the sentence, with a bar on the left.
private struct Quote: View {
    let text: String
    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            RoundedRectangle(cornerRadius: 1)
                .fill(Theme.border)
                .frame(width: 3)
            MarkdownText(content: text, style: .footnote)
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.leading, ActivityStyle.iconColumn + ActivityStyle.lineSpacing)
    }
}

/// The time since a moment, as "14 hr. ago".
func relative(_ time: String) -> String {
    DateFormatting.relative(from: time) ?? TimeFormatting.short(time)
}

extension RoomEvent {
    /// Role bindings can change after the event. Only state table roles encode an agent ID.
    func agentDisplay(in roles: [RoomRole]) -> (title: String, provider: String?) {
        let key = payload.str(type == "message" ? "by" : "role")
        let role = roles.first { $0.role == key }
        let title = (role?.name ?? key).capitalizedFirst
        let id = payload.str("agentId")
        let agent = id.isEmpty
            ? role.flatMap { !$0.agentId.isEmpty && key == "agent_\($0.agentId)" ? $0 : nil }
            : roles.first { $0.agentId == id }
        guard let agent else { return (title, nil) }
        let name = agent.agentName
        return (name.isEmpty || name == title ? title : "\(title) · \(name)", agent.agentProvider)
    }
}
