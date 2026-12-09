import SwiftUI
import QuickLook

/// The channel of a project (ADR 0015): the people of the team talk to the
/// bot of the project, see what it did and what woke it, answer its
/// questions, and apply or dismiss the changes of the settings that it
/// proposes.
struct ChannelView: View {
    @Environment(AppStore.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var store: ChannelStore
    let project: Project
    /// Whether the header button opens the page of the project (its issues
    /// and schedules). False: the issues are the page below, and the button
    /// goes back to them.
    var opensProject: Bool

    @State private var draft = ""
    /// Files of the next message.
    @State private var files: [PickedFile] = []
    @FocusState private var composerFocused: Bool
    @State private var previewURL: URL?
    @State private var gallery: ImageGallery?
    /// The end of the channel is on screen.
    @State private var end = ScrollEndState()

    init(project: Project, opensProject: Bool = false) {
        self.project = project
        self.opensProject = opensProject
        _store = State(initialValue: ChannelStore(projectId: project.id))
    }

    private var meId: String? {
        if case .authenticated(let user) = app.phase { return user.id }
        return nil
    }

    private var botName: String { store.bot?.name ?? "Bot" }

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()
            if store.isLoading && store.events.isEmpty {
                ProgressView().tint(Theme.textSecondary)
            } else {
                timeline
            }
        }
        .safeAreaInset(edge: .bottom) { footer }
        .navigationTitle(project.name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) {
                VStack(spacing: 1) {
                    Text(project.name)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(Theme.textPrimary)
                    Text(statusText)
                        .font(.caption2)
                        .foregroundStyle(statusColor)
                }
            }
            ToolbarItem(placement: .topBarTrailing) {
                if opensProject {
                    NavigationLink {
                        ProjectDetailView(project: project).hidesTabBar()
                    } label: {
                        Image(systemName: "square.stack")
                    }
                    .accessibilityLabel("Project \(project.name)")
                } else {
                    Button {
                        dismiss()
                    } label: {
                        Image(systemName: "checklist")
                    }
                    .accessibilityLabel("Issues of \(project.name)")
                }
            }
        }
        .quickLookPreview($previewURL)
        .fullScreenCover(item: $gallery) { gallery in
            ImageViewer(sources: gallery.sources, start: gallery.start)
        }
        .task { await store.load() }
        .task { await store.listen() }
        .refreshable { await store.load() }
        .onChange(of: store.sessionExpired) { _, expired in
            if expired { _Concurrency.Task { await app.handleUnauthorized() } }
        }
    }

    // MARK: - Status of the bot

    private var statusText: String {
        guard let bot = store.bot else { return "" }
        if bot.agentId == nil { return "No bot" }
        if bot.status == .error { return "\(bot.name): Error" }
        if bot.working { return "\(bot.name) is working" }
        if !bot.paused.isEmpty { return "\(bot.name) paused: \(bot.paused)" }
        if bot.limited { return "\(bot.name) reached its limit of turns" }
        if bot.ask != nil { return "\(bot.name) waits for you" }
        return "\(bot.name) is idle"
    }

    private var statusColor: Color {
        guard let bot = store.bot else { return Theme.textSecondary }
        if bot.status == .error { return Theme.roomStatus(.error) }
        if bot.working { return Theme.accent }
        if bot.ask != nil || bot.limited || !bot.paused.isEmpty { return Theme.warmAccent }
        return Theme.textSecondary
    }

    // MARK: - Timeline
    //
    // The channel uses the two kinds of rows of the activity of an issue
    // (RoomTimeline.swift): a line for what happened (a turn, an action of
    // the bot, a notice, a schedule) and a card for what someone wrote (a
    // message of a person or of the bot, a proposal). Every row shows the
    // time since, in one place.

    private var timeline: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    if store.events.isEmpty {
                        Text("Nothing happened in this channel yet. Ask the bot to plan the work, create issues, or report on the project.")
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                    }
                    ForEach(store.events) { event in
                        row(event).id(event.seq)
                    }
                    if let lines = store.workingLines {
                        WorkingCard(name: botName, provider: botProvider, lines: lines).id(Self.bubbleID)
                    }
                    ScrollEndMarker()
                }
                .padding(16)
                .reportsScrollEnd()
            }
            .observesScrollEnd(end)
            .scrollDismissesKeyboard(.interactively)
            .dismissesKeyboardOnTap()
            .scrollToEndButton(end, enabled: !store.events.isEmpty, proxy: proxy)
            .onAppear { scrollToEnd(proxy, animated: false) }
            // The footer (the question of the bot, the message box) gets its
            // height after the first layout; scroll again once it has it.
            .task {
                try? await _Concurrency.Task.sleep(for: .milliseconds(250))
                scrollToEnd(proxy, animated: false)
            }
            .onChange(of: store.bot?.ask) { _, _ in scrollToEnd(proxy, animated: true) }
            .onChange(of: store.events.last?.seq) { _, _ in scrollToEnd(proxy, animated: true) }
            .onChange(of: store.workingLines) { _, _ in scrollToEnd(proxy, animated: true) }
        }
    }

    /// The scroll id of the card of a running turn; the seqs of events are positive.
    private static let bubbleID = -1

    private func scrollToEnd(_ proxy: ScrollViewProxy, animated: Bool) {
        guard let last = store.workingLines != nil ? Self.bubbleID : store.events.last?.seq else { return }
        if animated {
            withAnimation { proxy.scrollTo(last, anchor: .bottom) }
        } else {
            proxy.scrollTo(last, anchor: .bottom)
        }
    }

    private var botProvider: String { store.bot?.agentProvider ?? "" }

    /// The mark of the bot: the brand of its agent, or a sparkle.
    private func botMark(_ size: CGFloat) -> some View {
        AgentMark(role: "bot", provider: botProvider, size: size)
    }

    @ViewBuilder
    private func row(_ event: ChannelEvent) -> some View {
        let p = event.payload
        switch event.type {
        case "message":
            if p.str("by") == "bot" {
                botMessage(event)
            } else {
                personMessage(event)
            }
        case "notice":
            ActivityLine(time: event.createdAt) {
                ChannelSymbol("bell")
            } text: {
                Text(p.str("text"))
            }
        case "schedule":
            scheduleLine(event)
        case "action":
            actionLine(event)
        case "quiet":
            VStack(alignment: .leading, spacing: 6) {
                ActivityLine(time: event.createdAt) {
                    botMark(ActivityStyle.lineAvatar)
                } text: {
                    strong(botName) + Text(" had nothing to do")
                }
                if !p.str("text").isEmpty {
                    ChannelQuote(text: p.str("text"))
                }
            }
        case "turn_started":
            ActivityLine(time: event.createdAt) {
                botMark(ActivityStyle.lineAvatar)
            } text: {
                strong(botName) + Text(p.int("attempt") > 1 ? " took turn \(p.int("attempt"))" : " took a turn")
            }
        case "bot_status":
            let failed = p.str("status") == "failed"
            ActivityLine(time: event.createdAt, danger: failed) {
                ChannelSymbol(failed ? "exclamationmark.triangle" : "pause.circle", danger: failed)
            } text: {
                Text(p.str("text").isEmpty ? "The bot is \(p.str("status"))." : p.str("text"))
            }
        case "proposal":
            ProposalCard(event: event, botName: botName, provider: botProvider, canDecide: app.canManageTeam, store: store)
        default:
            EmptyView()
        }
    }

    /// A name or a value in a sentence of a line.
    private func strong(_ s: String) -> Text {
        Text(s).foregroundColor(Theme.textPrimary).fontWeight(.medium)
    }

    /// A schedule that woke the bot, with what it asks below.
    private func scheduleLine(_ event: ChannelEvent) -> some View {
        let p = event.payload
        let name = p.str("scheduleName")
        return VStack(alignment: .leading, spacing: 6) {
            ActivityLine(time: event.createdAt) {
                ChannelSymbol("clock")
            } text: {
                name.isEmpty
                    ? Text("A schedule woke ") + strong(botName)
                    : Text("The schedule ") + strong(name) + Text(" woke ") + strong(botName)
            }
            if !p.str("text").isEmpty {
                ChannelQuote(text: p.str("text"))
            }
        }
    }

    /// Something the bot did. A comment on an issue shows its words below
    /// the line, as the comment of a move does on the issue page.
    private func actionLine(_ event: ChannelEvent) -> some View {
        let action = ChannelAction(event.payload)
        return VStack(alignment: .leading, spacing: 6) {
            ActivityLine(time: event.createdAt) {
                botMark(ActivityStyle.lineAvatar)
            } text: {
                if let ref = action.ref {
                    strong(botName) + Text(" " + action.verb + " ") + strong(ref) + Text(action.rest)
                } else {
                    strong(botName) + Text(" " + action.verb + action.rest)
                }
            }
            if !action.quote.isEmpty {
                ChannelQuote(text: action.quote)
            }
        }
    }

    /// A message of the bot, as a card: its mark, its name, what it waits
    /// for, the time since; then the text and the options of its question.
    private func botMessage(_ event: ChannelEvent) -> some View {
        let p = event.payload
        let options = p.strings("options")
        let recommended = p.int("recommended")
        return ActivityCard(time: event.createdAt) {
            botMark(ActivityStyle.avatar)
        } name: {
            Text(botName)
        } detail: {
            switch p.str("status") {
            case "waiting": Text("asks you").foregroundStyle(Theme.warmAccent).fontWeight(.medium)
            case "escalate": Text("needs you").foregroundStyle(Theme.warmAccent).fontWeight(.medium)
            case "stopped": Text("stopped").foregroundStyle(Theme.textSecondary)
            default: EmptyView()
            }
        } content: {
            VStack(alignment: .leading, spacing: 8) {
                MarkdownText(content: p.str("text"), style: ActivityStyle.text)
                if !options.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        ForEach(Array(options.enumerated()), id: \.offset) { index, option in
                            HStack(alignment: .firstTextBaseline, spacing: 6) {
                                Text("\(index + 1).").monospacedDigit()
                                Text(option).foregroundStyle(Theme.textPrimary)
                                if index == recommended {
                                    Text("Recommended")
                                        .font(.caption2.weight(.medium))
                                        .foregroundStyle(Theme.accent)
                                }
                            }
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                        }
                    }
                }
            }
        }
    }

    /// A message of a person, the current user included, as a card: the
    /// avatar, the name ("You"), the time since; then the text and files.
    private func personMessage(_ event: ChannelEvent) -> some View {
        let p = event.payload
        let mine = p.str("userId") == meId && meId != nil
        let user = app.data.user(for: p.str("userId"))
        let name = event.author.isEmpty ? (user?.name ?? "A person") : event.author
        return ActivityCard(time: event.createdAt) {
            UserAvatar(name: name, avatarUrl: user?.avatarUrl, size: ActivityStyle.avatar)
        } name: {
            Text(mine ? "You" : name)
        } detail: {
            EmptyView()
        } content: {
            VStack(alignment: .leading, spacing: 8) {
                if !p.str("text").isEmpty {
                    MarkdownText(content: p.str("text"), style: ActivityStyle.text)
                }
                messageFiles(event.files)
            }
        }
    }

    // MARK: - Files

    /// The files of a message: the images as thumbnails, the other files as
    /// rows with their size. A tap opens a file.
    @ViewBuilder
    private func messageFiles(_ files: [Attachment]) -> some View {
        if !files.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(files) { file in
                    Button {
                        open(file, among: files)
                    } label: {
                        if file.isImage {
                            AttachmentThumbnail(source: ImageSource(file), maxHeight: 180)
                        } else {
                            HStack(spacing: 8) {
                                Image(systemName: fileIcon(file.contentType))
                                    .foregroundStyle(Theme.textSecondary)
                                Text(file.name).lineLimit(1).truncationMode(.middle)
                                Spacer(minLength: 4)
                                Text(ByteFormatting.string(file.size))
                                    .foregroundStyle(Theme.textSecondary)
                            }
                            .font(.footnote)
                            .foregroundStyle(Theme.textPrimary)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 8)
                            .background(Theme.chipFill, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                        }
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(file.isImage ? "Image \(file.name)" : file.name)
                }
            }
        }
    }

    /// An image opens full screen with the other images of the message;
    /// another file opens in Quick Look.
    private func open(_ file: Attachment, among files: [Attachment]) {
        if file.isImage {
            gallery = ImageGallery(files: files, start: file)
        } else {
            _Concurrency.Task {
                do {
                    previewURL = try await AttachmentFiles.localURL(for: file)
                } catch {
                    store.errorMessage = "Could not open \(file.name)."
                }
            }
        }
    }

    // MARK: - Footer

    private var footer: some View {
        VStack(spacing: 10) {
            if let message = store.errorMessage {
                ErrorBanner(message: message) { store.errorMessage = nil }
            }
            if let ask = store.bot?.ask {
                askCard(ask)
            }
            if let bot = store.bot, bot.agentId == nil {
                Text("This project has no bot. Choose one in the workflow of the project.")
                    .font(.footnote)
                    .foregroundStyle(Theme.textSecondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(12)
                    .overlay(
                        RoundedRectangle(cornerRadius: ActivityStyle.radius)
                            .strokeBorder(Theme.border, style: StrokeStyle(lineWidth: 1, dash: [4]))
                    )
            } else {
                composer
            }
        }
        .padding(.horizontal, 16)
        .padding(.top, 8)
        .padding(.bottom, 6)
        .composerBackdrop()
    }

    /// The question that the bot waits on, as the decision card of the issue
    /// page. An option answers it as a message.
    private func askCard(_ ask: ProjectBotAsk) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(ask.status == "escalate" ? "\(botName) needs your decision" : "\(botName) asks you")
                .font(.footnote.weight(.semibold))
                .foregroundStyle(Theme.textPrimary)
            if ask.options.isEmpty {
                Text("Reply in the box below.")
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            } else {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(Array(ask.options.enumerated()), id: \.offset) { index, option in
                            optionButton(option, recommended: index == ask.recommended)
                        }
                    }
                }
                .disabled(store.isPosting)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        // Opaque: the channel scrolls under the footer.
        .background(Theme.warmAccent.opacity(0.08))
        .background(Theme.background)
        .clipShape(RoundedRectangle(cornerRadius: ActivityStyle.radius, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: ActivityStyle.radius).strokeBorder(Theme.warmAccent.opacity(0.45)))
    }

    @ViewBuilder
    private func optionButton(_ option: String, recommended: Bool) -> some View {
        if recommended {
            Button(option) { answer(option) }
                .buttonStyle(.borderedProminent)
                .tint(Theme.accent)
                .font(.footnote.weight(.medium))
        } else {
            Button(option) { answer(option) }
                .buttonStyle(.bordered)
                .tint(Theme.textSecondary)
                .font(.footnote.weight(.medium))
        }
    }

    private func answer(_ option: String) {
        _Concurrency.Task { _ = await store.post(option) }
    }

    private var hasInput: Bool {
        !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !files.isEmpty
    }

    private var canSend: Bool {
        hasInput && !store.isPosting
    }

    /// The message box: one frosted capsule with the attach button, the
    /// field and the send button inside it, as on the issue and chat pages.
    /// Files to send sit above the field, inside the box.
    private var composer: some View {
        VStack(alignment: .leading, spacing: 8) {
            if !files.isEmpty {
                PendingFilesList(files: files, disabled: store.isPosting) { file in
                    files.removeAll { $0.id == file.id }
                }
                .padding(.horizontal, 4)
                .padding(.top, 4)
            }
            HStack(alignment: .bottom, spacing: 8) {
                attachButton
                ComposerBarField(placeholder: "Write to the bot…", text: $draft, focused: $composerFocused, lines: 1...8)
                sendButton
            }
        }
        .padding(ComposerBar.inset)
        .composerCapsule(cornerRadius: files.isEmpty ? ComposerBar.radius : 22)
        .contentShape(Rectangle())
        .onTapGesture { composerFocused = true }
    }

    private var attachButton: some View {
        AttachmentMenu(
            disabled: store.isPosting,
            onPick: { files.append(contentsOf: $0) },
            onError: { store.errorMessage = $0 }
        ) {
            ComposerBarIcon(systemImage: "plus", enabled: !store.isPosting)
        }
        .accessibilityLabel("Attach files")
    }

    @ViewBuilder
    private var sendButton: some View {
        if !hasInput, store.bot?.working == true, let jobId = store.bot?.jobId {
            Button {
                _Concurrency.Task { await store.stop(jobId: jobId) }
            } label: {
                ComposerBarIcon(systemImage: "stop.fill", filled: true)
            }
            .buttonStyle(.plain)
            .disabled(store.isStopping)
            .accessibilityLabel("Stop turn")
        } else if store.isUploading {
            ComposerBarIcon(systemImage: "arrow.up", busy: true)
        } else {
            Button {
                let text = draft
                let sending = files
                _Concurrency.Task {
                    if await store.post(text, files: sending) {
                        draft = ""
                        files.removeAll { file in sending.contains { $0.id == file.id } }
                    }
                }
            } label: {
                ComposerBarIcon(systemImage: "arrow.up", filled: canSend, enabled: canSend)
            }
            .buttonStyle(.plain)
            .disabled(!canSend)
            .accessibilityLabel("Send")
        }
    }
}

/// A change of the settings that the bot proposes, as a card. An owner or
/// an admin applies it, and the change runs with the role of that person.
private struct ProposalCard: View {
    let event: ChannelEvent
    let botName: String
    let provider: String
    let canDecide: Bool
    let store: ChannelStore

    var body: some View {
        let p = event.payload
        let status = p.str("status")
        ActivityCard(time: event.createdAt) {
            AgentMark(role: "bot", provider: provider, size: ActivityStyle.avatar)
        } name: {
            Text(botName)
        } detail: {
            Text("proposes a change").foregroundStyle(Theme.textSecondary)
        } content: {
            VStack(alignment: .leading, spacing: 10) {
                Text(capitalized(p.str("summary")))
                    .font(.subheadline)
                    .foregroundStyle(Theme.textPrimary)
                if status == "pending" {
                    if canDecide {
                        HStack(spacing: 8) {
                            Button("Apply") {
                                _Concurrency.Task { _ = await store.decide(seq: event.seq, apply: true) }
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(Theme.accent)
                            Button("Dismiss") {
                                _Concurrency.Task { _ = await store.decide(seq: event.seq, apply: false) }
                            }
                            .buttonStyle(.bordered)
                            .tint(Theme.textSecondary)
                        }
                        .font(.footnote.weight(.medium))
                        .controlSize(.small)
                        .disabled(store.isDeciding)
                    } else {
                        Text("An owner or an admin of the team applies it.")
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                    }
                } else {
                    let who = event.author.isEmpty ? "a person" : event.author
                    SwiftUI.Label(
                        status == "applied" ? "Applied by \(who)" : "Dismissed by \(who)",
                        systemImage: status == "applied" ? "checkmark.circle.fill" : "xmark.circle"
                    )
                    .font(.footnote)
                    .foregroundStyle(status == "applied" ? Theme.accent : Theme.textSecondary)
                }
            }
        }
    }

    private func capitalized(_ s: String) -> String {
        guard let first = s.first else { return s }
        return String(first).uppercased() + String(s.dropFirst())
    }
}

/// The card of a running turn of the bot: the text that the agent writes
/// and a short line for each of its steps, as they come. The final reply
/// replaces it; the history does not keep it.
private struct WorkingCard: View {
    let name: String
    let provider: String
    let lines: [BotOutputLine]

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                AgentMark(role: "bot", provider: provider, size: ActivityStyle.avatar)
                Text(name)
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(Theme.textPrimary)
                Text("is working")
                    .font(.footnote)
                    .foregroundStyle(Theme.accent)
                Spacer(minLength: 0)
                ProgressView().controlSize(.small)
            }
            ForEach(lines) { line in
                if line.isStep {
                    // As a step of a turn in the chat (TurnItem).
                    HStack(spacing: 6) {
                        Image(systemName: "wrench.and.screwdriver")
                        Text(line.text).lineLimit(1)
                        Spacer(minLength: 0)
                    }
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
                    .padding(10)
                    .panel()
                } else {
                    MarkdownText(content: line.text, style: ActivityStyle.text)
                        .foregroundStyle(Theme.textSecondary)
                }
            }
        }
        .padding(ActivityStyle.padding)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.softCard, in: RoundedRectangle(cornerRadius: ActivityStyle.radius, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(name) is working")
    }
}

/// What the bot did, read from the text of an action event: a verb, the
/// issue it did it to, the rest of the sentence, and the words it wrote.
/// "wrote in the room of COT-26: …" (older events) and "commented on
/// COT-26" with a quote (newer ones) both read as a comment on COT-26.
struct ChannelAction {
    var verb: String
    var ref: String?
    var rest: String
    var quote: String

    init(_ p: [String: JSONValue]) {
        let text = p.str("text")
        let ref = p.str("identifier")
        quote = p.str("quote")
        let legacy = "wrote in the room of "
        if text.hasPrefix(legacy) {
            let body = text.dropFirst(legacy.count)
            let parts = body.split(separator: ":", maxSplits: 1)
            verb = "commented on"
            self.ref = parts.first.map { String($0).trimmingCharacters(in: .whitespaces) }
            rest = ""
            if quote.isEmpty, parts.count > 1 {
                quote = String(parts[1]).trimmingCharacters(in: .whitespaces)
            }
            return
        }
        if !ref.isEmpty, let range = text.range(of: ref) {
            verb = String(text[..<range.lowerBound]).trimmingCharacters(in: .whitespaces)
            self.ref = ref
            rest = String(text[range.upperBound...])
        } else {
            verb = text
            self.ref = nil
            rest = ""
        }
    }
}

/// An SF Symbol as the icon of a line of the channel.
private struct ChannelSymbol: View {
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

/// Words that belong to the line above, indented under its sentence with a
/// bar on the left; long words keep to three lines.
private struct ChannelQuote: View {
    let text: String
    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            RoundedRectangle(cornerRadius: 1)
                .fill(Theme.border)
                .frame(width: 3)
            Text(text)
                .font(.footnote)
                .foregroundStyle(Theme.textSecondary)
                .lineLimit(3)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.leading, ActivityStyle.iconColumn + ActivityStyle.lineSpacing)
    }
}
