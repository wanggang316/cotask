import SwiftUI
import QuickLook

/// The channel of a project (ADR 0015): the people of the team talk to the
/// bot of the project, see what it did and what woke it, answer its
/// questions, and apply or dismiss the changes of the settings that it
/// proposes.
struct ChannelView: View {
    @Environment(AppStore.self) private var app
    let project: Project
    var opensProject = false
    @State private var selectedChatId: String? = nil

    var body: some View {
        if case .authenticated(let user) = app.phase {
            ChannelScreen(
                project: project,
                opensProject: opensProject,
                userId: user.id,
                chatId: selectedChatId,
                onSelectChat: { selectedChatId = $0 }
            )
            .id("\(user.id)/\(selectedChatId ?? "home")")
        }
    }
}

private struct ChannelScreen: View {
    @State private var replyingTo: ChannelEvent?
    @State private var replyPart: ChannelEvent.ReplyTarget?
    @State private var editing: PendingMessage?
    @Environment(AppStore.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var store: ChannelStore
    let project: Project
    let chatId: String?
    let onSelectChat: (String?) -> Void
    /// Whether the header button opens the page of the project (its issues
    /// and schedules). False: the issues are the page below, and the button
    /// goes back to them.
    var opensProject: Bool

    @State private var chats: [BotChat] = []
    @State private var suggestions: [BotSuggestion] = []
    @State private var showSuggestionsSheet = false
    @State private var showCreateChat = false
    @State private var newChatTitle = ""
    @State private var showProject = false
    @State private var showProfile = false
    @State private var showActivityLog = false
    @State private var draft = ""
    /// Files of the next message.
    @State private var files: [PickedFile] = []
    @FocusState private var composerFocused: Bool
    @State private var previewURL: URL?
    @State private var gallery: ImageGallery?
    /// The end of the channel is on screen.
    @State private var end = ScrollEndState()

    init(project: Project, opensProject: Bool, userId: String, chatId: String?, onSelectChat: @escaping (String?) -> Void) {
        self.project = project
        self.opensProject = opensProject
        self.chatId = chatId
        self.onSelectChat = onSelectChat
        _store = State(initialValue: ChannelStore.open(projectId: project.id, userId: userId, chatId: chatId))
    }

    private var meId: String? {
        if case .authenticated(let user) = app.phase { return user.id }
        return nil
    }

    private var botName: String { store.bot?.name ?? "Bot" }

    private func openProject() {
        if opensProject {
            showProject = true
        } else {
            dismiss()
        }
    }

    private func projectSwipe(width: CGFloat) -> some Gesture {
        DragGesture().onEnded { drag in
            let distance = -drag.translation.width
            guard drag.startLocation.x >= width - 24,
                  distance >= 60,
                  distance > 2 * abs(drag.translation.height) else { return }
            openProject()
        }
    }

    var body: some View {
        GeometryReader { bounds in
            ZStack {
                Theme.background.ignoresSafeArea()
                if store.isLoading && store.events.isEmpty {
                    ProgressView().tint(Theme.textSecondary)
                } else {
                    timeline
                }
            }
            .safeAreaInset(edge: .top, spacing: 0) { chatSwitcherBar }
            .safeAreaInset(edge: .bottom) { footer }
            .simultaneousGesture(projectSwipe(width: bounds.size.width))
        }
        .navigationDestination(isPresented: $showProject) {
            ProjectDetailView(project: project).hidesTabBar()
        }
        .navigationTitle(project.name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) {
                VStack(spacing: 1) {
                    Text(project.name)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(Theme.textPrimary)
                    HStack(spacing: 4) {
                        if store.bot?.agentId != nil { botMark(16) }
                        Text(statusText)
                            .font(.caption2)
                            .foregroundStyle(statusColor)
                    }
                }
            }
            ToolbarItemGroup(placement: .topBarTrailing) {
                Menu {
                    Button {
                        showProfile = true
                    } label: {
                        SwiftUI.Label("Charter, Memory & Modes", systemImage: "book")
                    }
                    Button {
                        showActivityLog.toggle()
                    } label: {
                        SwiftUI.Label(
                            showActivityLog ? "Hide Activity Log" : "Show Activity Log",
                            systemImage: showActivityLog ? "eye.slash" : "clock.arrow.circlepath"
                        )
                    }
                    Divider()
                    Button {
                        showCreateChat = true
                    } label: {
                        SwiftUI.Label("New Topic Chat", systemImage: "plus.bubble")
                    }
                    Button {
                        _Concurrency.Task { await store.startFreshSession() }
                    } label: {
                        SwiftUI.Label("Fresh Session", systemImage: "arrow.counterclockwise")
                    }
                    Button {
                        _Concurrency.Task { await store.forgetWork() }
                    } label: {
                        SwiftUI.Label("Forget Active Work", systemImage: "eraser")
                    }
                    if let activeChatId = chatId {
                        Button(role: .destructive) {
                            _Concurrency.Task {
                                _ = try? await APIClient.shared.closeBotChat(projectId: project.id, chatId: activeChatId)
                                await loadChats()
                                onSelectChat(nil)
                            }
                        } label: {
                            SwiftUI.Label("Close Topic", systemImage: "archivebox")
                        }
                    }
                } label: {
                    Image(systemName: "ellipsis.circle")
                }
                .accessibilityLabel("Bot options")
                Button(action: openProject) {
                    Image(systemName: opensProject ? "square.stack" : "checklist")
                }
                .accessibilityLabel(opensProject ? "Project \(project.name)" : "Issues of \(project.name)")
            }
        }
        .alert("New topic chat", isPresented: $showCreateChat) {
            TextField("Topic title", text: $newChatTitle)
            Button("Create") {
                let title = newChatTitle.trimmingCharacters(in: .whitespacesAndNewlines)
                newChatTitle = ""
                guard !title.isEmpty else { return }
                _Concurrency.Task {
                    if let created = try? await APIClient.shared.createBotChat(projectId: project.id, title: title) {
                        await loadChats()
                        onSelectChat(created.id)
                    }
                }
            }
            Button("Cancel", role: .cancel) { newChatTitle = "" }
        }
        .sheet(isPresented: $showProfile) {
            BotProfileSheet(projectId: project.id, canEditCharter: app.canManageTeam)
        }
        .sheet(isPresented: $showSuggestionsSheet) {
            NavigationStack {
                List {
                    if suggestions.isEmpty {
                        Text("No open suggestions.").foregroundStyle(Theme.textSecondary)
                    } else {
                        ForEach(suggestions) { sug in
                            VStack(alignment: .leading, spacing: 6) {
                                Text(sug.title).font(.subheadline.weight(.semibold))
                                if !sug.rationale.isEmpty {
                                    Text(sug.rationale).font(.caption).foregroundStyle(Theme.textSecondary)
                                }
                                HStack(spacing: 10) {
                                    Button("Create issue") {
                                        _Concurrency.Task {
                                            try? await APIClient.shared.acceptBotSuggestion(projectId: project.id, suggestionId: sug.id)
                                            await loadSuggestions()
                                        }
                                    }
                                    .buttonStyle(.borderedProminent)
                                    .controlSize(.small)
                                    Button("Snooze") {
                                        _Concurrency.Task {
                                            _ = try? await APIClient.shared.snoozeBotSuggestion(projectId: project.id, suggestionId: sug.id, days: 7)
                                            await loadSuggestions()
                                        }
                                    }
                                    .buttonStyle(.bordered)
                                    .controlSize(.small)
                                    Button("Dismiss", role: .destructive) {
                                        _Concurrency.Task {
                                            _ = try? await APIClient.shared.dismissBotSuggestion(projectId: project.id, suggestionId: sug.id)
                                            await loadSuggestions()
                                        }
                                    }
                                    .buttonStyle(.borderless)
                                    .controlSize(.small)
                                }
                            }
                            .padding(.vertical, 4)
                        }
                    }
                }
                .navigationTitle("Suggestions")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) {
                        Button("Done") { showSuggestionsSheet = false }
                    }
                }
            }
        }
        .sheet(item: $editing) { item in
            MessageEditor(item: item, store: store)
        }
        .quickLookPreview($previewURL)
        .fullScreenCover(item: $gallery) { gallery in
            ImageViewer(sources: gallery.sources, start: gallery.start)
        }
        .task { await store.load() }
        .task { await loadChats() }
        .task { await loadSuggestions() }
        .task { await store.listen() }
        .task { await store.watchOwnerWork() }
        .refreshable {
            await store.load()
            await loadChats()
            await loadSuggestions()
        }
        .onChange(of: store.sessionExpired) { _, expired in
            if expired { _Concurrency.Task { await app.handleUnauthorized() } }
        }
    }

    private func loadChats() async {
        if let list = try? await APIClient.shared.botChats(projectId: project.id, status: "all") {
            chats = list
        }
    }

    private func loadSuggestions() async {
        if let list = try? await APIClient.shared.botSuggestions(projectId: project.id, status: "open") {
            suggestions = list
        }
    }

    @ViewBuilder
    private var chatSwitcherBar: some View {
        let openChats = chats.filter { $0.status == "open" }
        let closedChats = chats.filter { $0.status == "closed" }
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                Button {
                    onSelectChat(nil)
                } label: {
                    Text("Home")
                        .font(.caption.weight(chatId == nil ? .semibold : .regular))
                        .padding(.horizontal, 10)
                        .padding(.vertical, 5)
                        .background(chatId == nil ? Theme.accent.opacity(0.18) : Theme.softCard, in: Capsule())
                        .foregroundStyle(chatId == nil ? Theme.accent : Theme.textSecondary)
                }
                .buttonStyle(.plain)

                ForEach(openChats) { c in
                    let active = chatId == c.id
                    Button {
                        onSelectChat(c.id)
                    } label: {
                        Text(c.title)
                            .font(.caption.weight(active ? .semibold : .regular))
                            .lineLimit(1)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 5)
                            .background(active ? Theme.accent.opacity(0.18) : Theme.softCard, in: Capsule())
                            .foregroundStyle(active ? Theme.accent : Theme.textSecondary)
                    }
                    .buttonStyle(.plain)
                }

                Button {
                    showCreateChat = true
                } label: {
                    SwiftUI.Label("New topic", systemImage: "plus")
                        .font(.caption)
                        .padding(.horizontal, 9)
                        .padding(.vertical, 5)
                        .background(Theme.softCard, in: Capsule())
                        .foregroundStyle(Theme.textSecondary)
                }
                .buttonStyle(.plain)

                if !suggestions.isEmpty {
                    Button {
                        showSuggestionsSheet = true
                    } label: {
                        SwiftUI.Label("Suggestions (\(suggestions.count))", systemImage: "lightbulb")
                            .font(.caption.weight(.medium))
                            .padding(.horizontal, 9)
                            .padding(.vertical, 5)
                            .background(Theme.warmAccent.opacity(0.18), in: Capsule())
                            .foregroundStyle(Theme.warmAccent)
                    }
                    .buttonStyle(.plain)
                }

                if !closedChats.isEmpty {
                    Menu {
                        ForEach(closedChats) { c in
                            Button("Reopen \(c.title)") {
                                _Concurrency.Task {
                                    if let reopened = try? await APIClient.shared.openBotChat(projectId: project.id, chatId: c.id) {
                                        await loadChats()
                                        onSelectChat(reopened.id)
                                    }
                                }
                            }
                        }
                    } label: {
                        SwiftUI.Label("Archived (\(closedChats.count))", systemImage: "archivebox")
                            .font(.caption)
                            .padding(.horizontal, 9)
                            .padding(.vertical, 5)
                            .background(Theme.softCard, in: Capsule())
                            .foregroundStyle(Theme.textSecondary)
                    }
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 8)
        }
        .background(Theme.background)
        .overlay(alignment: .bottom) {
            Divider().overlay(Theme.border)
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

    // Keep the action as a fallback if its source is outside the channel page.
    // Hide quiet and turn_started noise unless activity log is toggled on.
    private var timelineEvents: [ChannelEvent] {
        let sources = Set(store.events.filter { !$0.parts.isEmpty }.map(\.seq))
        return store.events.filter { ev in
            if !showActivityLog && (ev.type == "quiet" || ev.type == "turn_started") {
                return false
            }
            return ev.type != "action" || !sources.contains(ev.payload.int("sourceSeq"))
        }
    }

    private var timeline: some View {
        let events = timelineEvents
        return ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    if store.events.isEmpty && store.pending.isEmpty {
                        Text("Nothing happened in this channel yet. Ask the bot to plan the work, create issues, or report on the project.")
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                    }
                    ForEach(Array(events.enumerated()), id: \.element.seq) { index, event in
                        VStack(alignment: .leading, spacing: 14) {
                            if event.type == "message",
                               ConversationTime.shows(event.createdAt, after: index > 0 ? events[index - 1].createdAt : nil) {
                                ConversationTime(time: event.createdAt)
                            }
                            row(event)
                        }
                        .id(event.seq)
                    }
                    if let lines = store.workingLines {
                        WorkingSteps(name: botName, provider: botProvider, lines: lines).id(Self.bubbleID)
                    }
                    ForEach(store.pending) { item in
                        outgoing(item)
                    }
                    ScrollEndMarker()
                }
                .padding(16)
                .reportsScrollEnd()
            }
            .observesScrollEnd(end)
            .scrollDismissesKeyboard(.interactively)
            .dismissesKeyboardOnTap()
            .scrollToEndButton(end, enabled: !store.events.isEmpty || !store.pending.isEmpty, proxy: proxy)
            .onAppear { scrollToEnd(proxy, animated: false) }
            // The footer (the question of the bot, the message box) gets its
            // height after the first layout; scroll again once it has it.
            .task {
                try? await _Concurrency.Task.sleep(for: .milliseconds(250))
                scrollToEnd(proxy, animated: false)
            }
            .onChange(of: store.bot?.ask) { _, _ in scrollToEnd(proxy, animated: true) }
            .onChange(of: store.events.last?.seq) { _, _ in scrollToEnd(proxy, animated: true) }
            .onChange(of: store.pending.last?.id) { _, _ in scrollToEnd(proxy, animated: true) }
            .onChange(of: store.workingLines) { _, _ in scrollToEnd(proxy, animated: true) }
        }
    }

    /// The scroll id of the card of a running turn; the seqs of events are positive.
    private static let bubbleID = -1

    private func scrollToEnd(_ proxy: ScrollViewProxy, animated: Bool) {
        let serverEnd = store.workingLines != nil ? Self.bubbleID : timelineEvents.last?.seq
        guard let last = store.pending.last.map({ AnyHashable($0.id) }) ?? serverEnd.map(AnyHashable.init) else { return }
        if animated {
            withAnimation { proxy.scrollTo(last, anchor: .bottom) }
        } else {
            proxy.scrollTo(last, anchor: .bottom)
        }
    }

    private var botProvider: String { store.bot?.agentProvider ?? "" }

    /// The mark of the bot: the brand of its agent, or a generic icon.
    private func botMark(_ size: CGFloat) -> some View {
        AgentIconTile(provider: botProvider, size: size, circle: true)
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
                ForEach(event.parts) { part in
                    destination(part, for: event)
                }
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
        case "fresh_session":
            HStack(spacing: 8) {
                Rectangle().fill(Theme.border).frame(height: 1)
                Text(p.str("text").isEmpty ? "Fresh session" : p.str("text"))
                    .font(.caption2)
                    .foregroundStyle(Theme.textSecondary)
                Rectangle().fill(Theme.border).frame(height: 1)
            }
            .padding(.vertical, 4)
        case "external_escalation":
            VStack(alignment: .leading, spacing: 6) {
                ActivityLine(time: event.createdAt, danger: true) {
                    ChannelSymbol("exclamationmark.triangle", danger: true)
                } text: {
                    Text("Human review required")
                }
                if !p.str("text").isEmpty {
                    ChannelQuote(text: p.str("text"))
                }
            }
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
            if let work = store.ownerWork(for: event) {
                SwiftUI.Label(work.label, systemImage: work.symbol)
                    .font(.caption.weight(.medium))
                    .foregroundStyle(work == .failed ? Theme.danger : work == .active ? Theme.accent : Theme.textSecondary)
                    .padding(.leading, ActivityStyle.lineAvatar + 8)
            }
            if !action.quote.isEmpty {
                ChannelQuote(text: action.quote)
            }
        }
    }

    /// A message of the bot: its text on the page, with no box, as an
    /// answer in a chat. A question with options ends with a card of them:
    /// a tap answers while the bot waits; later, the card shows the answer.
    private func botMessage(_ event: ChannelEvent) -> some View {
        let p = event.payload
        let options = p.strings("options")
        let status = p.str("status")
        let asks = status == "waiting" || status == "escalate"
        let open = isOpenAsk(event)
        let questions = open ? (store.bot?.ask?.questions ?? []) : []
        let isStructuredAsk = questions.count > 1 || questions.contains { $0.multi || !$0.question.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || $0.options.isEmpty }
        let label: String? = switch status {
        case "waiting" where options.isEmpty && questions.isEmpty: "\(botName) asks you"
        case "escalate" where options.isEmpty && questions.isEmpty: "\(botName) needs your decision"
        case "stopped": "Stopped"
        default: nil
        }
        return VStack(alignment: .leading, spacing: 10) {
            // The channel has several people: the bot says who it is when
            // it speaks after someone else.
            if speaksAfterSomeoneElse(event) {
                HStack(spacing: 6) {
                    botMark(ActivityStyle.lineAvatar)
                    Text(botName)
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(Theme.textPrimary)
                }
            }
            if let label {
                Text(label)
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(status == "stopped" ? Theme.textSecondary : Theme.warmAccent)
            }
            MarkdownText(content: p.str("text"), style: ActivityStyle.text)
            if asks, isStructuredAsk {
                StructuredAskCard(
                    title: status == "escalate" ? "\(botName) needs your decision" : "\(botName) asks you",
                    questions: questions,
                    enabled: open && !store.isDeciding,
                    onSubmit: { answers in
                        _Concurrency.Task { await store.answerAsk(answers) }
                    }
                )
            } else if asks, !options.isEmpty {
                ChoiceCard(
                    title: status == "escalate" ? "\(botName) needs your decision" : "\(botName) asks you",
                    options: options,
                    recommended: p.int("recommended"),
                    chosen: chosenOption(after: event, among: options),
                    enabled: open && !store.isPosting,
                    onChoose: answer
                )
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    /// Whether the message before this one, if any, is not the bot's.
    private func speaksAfterSomeoneElse(_ event: ChannelEvent) -> Bool {
        guard let previous = store.events.last(where: { $0.seq < event.seq && $0.type == "message" }) else { return true }
        return previous.payload.str("by") != "bot"
    }

    /// The option that a person answered a question with: the first message
    /// of a person after it that says one of the options.
    private func chosenOption(after event: ChannelEvent, among options: [String]) -> Int? {
        for later in store.events where later.seq > event.seq && later.type == "message" {
            if later.payload["replyTo"] != nil { continue }
            if later.payload.str("by") == "bot" { return nil }
            let text = later.payload.str("text").trimmingCharacters(in: .whitespacesAndNewlines)
            if let i = options.firstIndex(of: text) { return i }
            return nil
        }
        return nil
    }

    /// Whether the bot still waits on this question: it is its last message
    /// and the bot has a question open.
    private func isOpenAsk(_ event: ChannelEvent) -> Bool {
        guard store.bot?.ask != nil else { return false }
        return store.events.last { $0.type == "message" && $0.payload.str("by") == "bot" }?.seq == event.seq
    }

    private func personMessage(_ event: ChannelEvent) -> some View {
        let p = event.payload
        let owner = p.str("by") == "owner"
        let mine = !owner && meId == p.str("userId")
        return VStack(alignment: mine ? .trailing : .leading, spacing: 6) {
            if owner {
                Text("Owner · \(p.str("identifier"))")
                    .font(.footnote.weight(.semibold))
            }
            if !p.str("quote").isEmpty {
                quote(p.str("quote"))
            }
            if owner {
                MarkdownText(content: p.str("text"), style: ActivityStyle.text)
            } else {
                personBubble(event)
            }
            Group {
                if event.replyTargets.count > 1 {
                    Menu {
                        ForEach(event.replyTargets, id: \.part) { target in
                            Button(target.label) { selectReply(event, part: target) }
                        }
                    } label: { replyLabel }
                } else {
                    Button { selectReply(event, part: event.replyTargets.first) } label: { replyLabel }
                }
            }
            .buttonStyle(.plain)
            .foregroundStyle(Theme.textSecondary)
            .accessibilityIdentifier("reply-\(event.seq)")
        }
        .frame(maxWidth: .infinity, alignment: mine ? .trailing : .leading)
    }

    private var replyLabel: some View {
        SwiftUI.Label("Reply", systemImage: "arrowshape.turn.up.left")
            .font(.footnote.weight(.medium))
            .padding(.vertical, 4)
    }

    private func selectReply(_ event: ChannelEvent, part: ChannelEvent.ReplyTarget?) {
        replyingTo = event
        replyPart = part
        composerFocused = true
    }

    private func quote(_ text: String) -> some View {
        Text(text)
            .font(.footnote)
            .foregroundStyle(Theme.textSecondary)
            .lineLimit(2)
            .padding(.leading, 8)
            .overlay(alignment: .leading) {
                Capsule().fill(Theme.border).frame(width: 3)
            }
    }

    /// A message of a person: yours as a bubble on the right, another
    /// person's as a bubble on the left under their name.
    @ViewBuilder
    private func personBubble(_ event: ChannelEvent) -> some View {
        let p = event.payload
        let mine = meId != nil && p.str("userId") == meId
        if mine {
            MyBubble(text: p.str("text")) { messageFiles(event.files, trailing: true) }
        } else {
            let user = app.data.user(for: p.str("userId"))
            let name = event.author.isEmpty ? (user?.name ?? "A person") : event.author
            PersonBubble(name: name, avatarUrl: user?.avatarUrl, text: p.str("text")) {
                messageFiles(event.files, trailing: false)
            }
        }
    }

    private func destination(_ part: ChannelPart, for event: ChannelEvent) -> some View {
        let mine = meId != nil && event.payload.str("userId") == meId
        let pending = part.handling == "pending"
        let failed = part.handling == "failed"
        return VStack(alignment: .leading, spacing: 6) {
            if event.parts.count > 1 || part.sourceText != event.payload.str("text") {
                Text("\(part.part). \(part.sourceText)")
                    .font(.subheadline)
                    .foregroundStyle(Theme.textPrimary)
            }
            HStack(spacing: 6) {
                if failed {
                    Image(systemName: "exclamationmark.circle")
                } else if pending {
                    Image(systemName: "questionmark.circle")
                } else {
                    Image(systemName: "arrow.turn.down.right")
                    Text(part.identifier.isEmpty ? "Issue unavailable" : part.identifier)
                        .fontWeight(.semibold)
                }
                Text(part.status)
            }
            .font(.footnote)
            .foregroundStyle(pending || failed ? Theme.warmAccent : Theme.textSecondary)
            if let work = store.ownerWork(source: event.seq, part: part.part) {
                SwiftUI.Label(work.label, systemImage: work.symbol)
                    .font(.caption.weight(.medium))
                    .foregroundStyle(work == .failed ? Theme.danger : work == .active ? Theme.accent : Theme.textSecondary)
            }
            if failed {
                Text("Ask the bot to retry message #\(event.seq), part \(part.part) when the owner is available.")
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
            if pending && mine {
                ForEach(part.candidates) { candidate in
                    choice("\(candidate.identifier)  \(candidate.title)", target: candidate.id, seq: event.seq, part: part.part)
                }
                choice("New issue", target: "new", seq: event.seq, part: part.part)
            }
        }
        .frame(maxWidth: .infinity, alignment: mine ? .trailing : .leading)
    }

    private func choice(_ label: String, target: String, seq: Int, part: Int) -> some View {
        Button {
            _Concurrency.Task { await store.choose(seq: seq, part: part, target: target) }
        } label: {
            SwiftUI.Label(label, systemImage: target == "new" ? "plus" : "arrow.right")
                .font(.subheadline.weight(.medium))
                .multilineTextAlignment(.leading)
                .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
                .padding(.horizontal, 12)
                .background(Theme.chipFill, in: RoundedRectangle(cornerRadius: 10))
        }
        .buttonStyle(.plain)
        .disabled(store.isDeciding)
    }

    private func outgoing(_ item: PendingMessage) -> some View {
        HStack(spacing: 4) {
            if item.status == .sending {
                ProgressView().controlSize(.small).frame(width: 44).accessibilityLabel("Sending")
            } else {
                Menu {
                    Button("Resend") { store.retry(item) }.disabled(store.isPosting)
                    Button("Edit") { editing = item }
                    Button("Delete", role: .destructive) { store.delete(item) }
                } label: {
                    Image(systemName: "exclamationmark.circle.fill")
                        .foregroundStyle(.red)
                        .frame(width: 44, height: 44)
                }
                .accessibilityLabel("Message actions")
            }
            MyBubble(text: item.text) {
                ForEach(item.files) { file in
                    SwiftUI.Label(file.name, systemImage: fileIcon(file.contentType))
                        .font(.footnote)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .padding(10)
                        .background(Theme.chipFill, in: RoundedRectangle(cornerRadius: 8))
                }
                if item.status == .unknown {
                    Text("Delivery unknown").font(.caption).foregroundStyle(Theme.textSecondary)
                }
            }.content
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
    }

    // MARK: - Files

    /// The files of a message: the images as thumbnails, the other files as
    /// rows with their size. A tap opens a file.
    @ViewBuilder
    private func messageFiles(_ files: [Attachment], trailing: Bool) -> some View {
        if !files.isEmpty {
            VStack(alignment: trailing ? .trailing : .leading, spacing: 6) {
                ForEach(files) { file in
                    Button {
                        open(file, among: files)
                    } label: {
                        if file.isImage {
                            AttachmentThumbnail(source: ImageSource(file), maxHeight: 180, fitsFrameToImage: true)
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
            // A question with options is a card in the conversation; one
            // without options needs only the message box.
            if replyingTo == nil, let bot = store.bot, bot.agentId == nil {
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
                if let event = replyingTo {
                    HStack {
                        let text = replyPart?.sourceText ?? event.payload.str("text")
                        quote(text.isEmpty ? event.files.first?.name ?? "Attachment" : text)
                        Spacer()
                        Button {
                            replyingTo = nil
                            replyPart = nil
                        } label: {
                            Image(systemName: "xmark.circle.fill")
                                .foregroundStyle(Theme.textSecondary)
                                .frame(width: 36, height: 36)
                        }
                        .accessibilityLabel("Cancel reply")
                    }
                }
                composer
            }
        }
        .padding(.horizontal, 16)
        .padding(.top, 8)
        .padding(.bottom, 6)
        .composerBackdrop()
    }

    private func answer(_ option: String) {
        store.send(option, files: [])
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
                PendingFilesList(files: files) { file in
                    files.removeAll { $0.id == file.id }
                }
                .padding(.horizontal, 4)
                .padding(.top, 4)
            }
            HStack(alignment: .bottom, spacing: 8) {
                attachButton
                ComposerBarField(placeholder: replyingTo == nil ? "Write to the bot…" : "Reply…", text: $draft, focused: $composerFocused, lines: 1...8)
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
            onPick: { files.append(contentsOf: $0) },
            onError: { store.errorMessage = $0 }
        ) {
            ComposerBarIcon(systemImage: "plus")
        }
        .accessibilityLabel("Attach files")
    }

    @ViewBuilder
    private var sendButton: some View {
        if !hasInput, replyingTo == nil, store.bot?.working == true, let jobId = store.bot?.jobId {
            Button {
                _Concurrency.Task { await store.stop(jobId: jobId) }
            } label: {
                ComposerBarIcon(systemImage: "stop.fill", filled: true)
            }
            .buttonStyle(.plain)
            .disabled(store.isStopping)
            .accessibilityLabel("Stop turn")
        } else {
            Button {
                if store.send(draft, files: files, replyTo: replyingTo?.seq, replyPart: replyPart?.part ?? replyingTo?.pendingReplyPart) != nil {
                    replyingTo = nil
                    replyPart = nil
                    draft = ""
                    files = []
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

private struct MessageEditor: View {
    @Environment(\.dismiss) private var dismiss
    @State var item: PendingMessage
    let store: ChannelStore
    @State private var error: String?

    var body: some View {
        NavigationStack {
            VStack(alignment: .leading, spacing: 12) {
                if let error { ErrorBanner(message: error) { self.error = nil } }
                TextEditor(text: $item.text)
                    .accessibilityLabel("Message")
                PendingFilesList(files: item.files) { file in
                    item.files.removeAll { $0.id == file.id }
                }
                AttachmentMenu(onPick: { item.files.append(contentsOf: $0) }, onError: { error = $0 }) {
                    SwiftUI.Label("Attach files", systemImage: "paperclip")
                }
            }
            .padding()
            .navigationTitle("Edit message")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Send") {
                        if store.retry(item) != nil { dismiss() }
                    }
                    .disabled(store.isPosting || (item.files.isEmpty && item.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty))
                }
            }
            .onChange(of: store.pending.map(\.id)) { _, ids in
                if !ids.contains(item.id) { dismiss() }
            }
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
            AgentIconTile(provider: provider, size: ActivityStyle.avatar, circle: true)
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

/// The answer to come while the bot works: the text that it writes and
/// a quiet line for each of its steps, as they come, then a line that it
/// works. The final reply replaces it; the history does not keep it.
private struct WorkingSteps: View {
    let name: String
    let provider: String
    let lines: [BotOutputLine]

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            ForEach(lines) { line in
                if line.isStep {
                    AgentStepLine(icon: "terminal", text: line.text)
                } else {
                    MarkdownText(content: line.text, style: ActivityStyle.text)
                }
            }
            WorkingLine(provider: provider, text: "\(name) is working…")
        }
        .frame(maxWidth: .infinity, alignment: .leading)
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

/// Charter and durable memory viewer/editor for a project bot.
private struct BotProfileSheet: View {
    @Environment(\.dismiss) private var dismiss
    let projectId: String
    let canEditCharter: Bool

    @State private var tab = 0
    @State private var purpose = ""
    @State private var howIWork = ""
    @State private var neverRules = ""
    @State private var charterVersion = 1
    @State private var codeWorkMode = "delegate"
    @State private var askMode = "structured"
    @State private var defaultModel = ""
    @State private var defaultThinkingLevel = ""
    @State private var lookAroundEnabled = false
    @State private var lookAroundIntervalMin = 1440
    @State private var lookAroundFocus = ""
    @State private var facts: [BotMemoryFact] = []
    @State private var topics: [BotMemoryTopicSummary] = []
    @State private var newFact = ""
    @State private var selectedTopic: BotMemoryTopic?
    @State private var isSaving = false
    @State private var errorMessage: String?

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                Picker("Section", selection: $tab) {
                    Text("Charter").tag(0)
                    Text("Memory").tag(1)
                    Text("Modes").tag(2)
                }
                .pickerStyle(.segmented)
                .padding()

                if tab == 0 {
                    Form {
                        Section("Purpose") {
                            TextField("One-sentence purpose", text: $purpose)
                                .disabled(!canEditCharter)
                        }
                        Section("How I work") {
                            TextEditor(text: $howIWork)
                                .frame(minHeight: 90)
                                .disabled(!canEditCharter)
                        }
                        Section("Never") {
                            TextEditor(text: $neverRules)
                                .frame(minHeight: 70)
                                .disabled(!canEditCharter)
                        }
                        if canEditCharter {
                            Section {
                                Button(isSaving ? "Saving…" : "Save Charter (v\(charterVersion))") {
                                    _Concurrency.Task { await saveCharter() }
                                }
                                .disabled(isSaving)
                            }
                        }
                        if let errorMessage {
                            Section { Text(errorMessage).foregroundStyle(Theme.danger) }
                        }
                    }
                } else if tab == 2 {
                    Form {
                        Section("Operating modes") {
                            Picker("Code work", selection: $codeWorkMode) {
                                Text("Delegate to workers").tag("delegate")
                                Text("Direct in workspace").tag("direct")
                            }
                            .disabled(!canEditCharter)
                            Picker("Questions", selection: $askMode) {
                                Text("Structured Needs you").tag("structured")
                                Text("Plain chat").tag("chat")
                            }
                            .disabled(!canEditCharter)
                        }
                        Section("Model defaults") {
                            TextField("Default model override", text: $defaultModel)
                                .textInputAutocapitalization(.never)
                                .disabled(!canEditCharter)
                            TextField("Thinking level (e.g. medium, high)", text: $defaultThinkingLevel)
                                .textInputAutocapitalization(.never)
                                .disabled(!canEditCharter)
                        }
                        Section("Proactive Look-Around") {
                            Toggle("Periodic read-only scan", isOn: $lookAroundEnabled)
                                .disabled(!canEditCharter)
                            Stepper("Every \(lookAroundIntervalMin) min", value: $lookAroundIntervalMin, in: 30...10080, step: 30)
                                .disabled(!canEditCharter)
                            TextField("Scan focus (optional)", text: $lookAroundFocus)
                                .disabled(!canEditCharter)
                            if canEditCharter {
                                Button("Run scan now") {
                                    _Concurrency.Task {
                                        try? await APIClient.shared.runLookAround(projectId: projectId)
                                    }
                                }
                            }
                        }
                        if canEditCharter {
                            Section {
                                Button(isSaving ? "Saving…" : "Save Modes") {
                                    _Concurrency.Task { await saveSettings() }
                                }
                                .disabled(isSaving)
                            }
                        }
                        if let errorMessage {
                            Section { Text(errorMessage).foregroundStyle(Theme.danger) }
                        }
                    }
                } else {
                    List {
                        Section("Add durable fact") {
                            HStack {
                                TextField("Fact (no secrets or live task state)", text: $newFact)
                                Button("Add") {
                                    _Concurrency.Task { await addFact() }
                                }
                                .disabled(newFact.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || isSaving)
                            }
                        }
                        Section("Facts (\(facts.count))") {
                            if facts.isEmpty {
                                Text("No facts stored yet.").foregroundStyle(Theme.textSecondary)
                            } else {
                                ForEach(facts) { fact in
                                    VStack(alignment: .leading, spacing: 4) {
                                        Text(fact.content)
                                        Text(String(fact.createdAt.prefix(10)))
                                            .font(.caption2)
                                            .foregroundStyle(Theme.textSecondary)
                                    }
                                    .swipeActions(edge: .trailing) {
                                        Button(role: .destructive) {
                                            _Concurrency.Task { await forgetFact(fact.id) }
                                        } label: {
                                            SwiftUI.Label("Forget", systemImage: "trash")
                                        }
                                    }
                                }
                            }
                        }
                        if !topics.isEmpty {
                            Section("Topic notes (\(topics.count))") {
                                ForEach(topics) { topic in
                                    Button {
                                        _Concurrency.Task { await openTopic(topic.slug) }
                                    } label: {
                                        HStack {
                                            Text(topic.title)
                                            Spacer()
                                            Text(topic.slug).font(.caption).foregroundStyle(Theme.textSecondary)
                                        }
                                    }
                                }
                            }
                        }
                        if let errorMessage {
                            Section { Text(errorMessage).foregroundStyle(Theme.danger) }
                        }
                    }
                }
            }
            .navigationTitle("Bot Charter & Memory")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button("Done") { dismiss() }
                }
            }
            .sheet(item: $selectedTopic) { topic in
                NavigationStack {
                    ScrollView {
                        MarkdownView(content: topic.content)
                            .padding()
                    }
                    .navigationTitle(topic.title)
                    .toolbar {
                        ToolbarItem(placement: .topBarTrailing) {
                            Button("Close") { selectedTopic = nil }
                        }
                    }
                }
            }
            .task { await loadAll() }
        }
    }

    private func loadAll() async {
        do {
            async let ch = APIClient.shared.botCharter(projectId: projectId)
            async let mem = APIClient.shared.botMemory(projectId: projectId)
            async let cfg = APIClient.shared.botSettings(projectId: projectId)
            async let la = APIClient.shared.lookAround(projectId: projectId)
            let charter = try await ch
            let memory = try await mem
            let settings = try await cfg
            let look = try await la
            purpose = charter.purpose
            howIWork = charter.howIWork
            neverRules = charter.neverRules
            charterVersion = charter.version
            facts = memory.facts
            topics = memory.topics
            codeWorkMode = settings.codeWorkMode
            askMode = settings.askMode
            defaultModel = settings.defaultModel
            defaultThinkingLevel = settings.defaultThinkingLevel
            lookAroundEnabled = look.enabled
            lookAroundIntervalMin = max(30, look.intervalMin)
            lookAroundFocus = look.focus
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func saveSettings() async {
        isSaving = true
        defer { isSaving = false }
        do {
            let saved = try await APIClient.shared.updateBotSettings(
                projectId: projectId,
                codeWorkMode: codeWorkMode,
                askMode: askMode,
                defaultModel: defaultModel,
                defaultThinkingLevel: defaultThinkingLevel
            )
            codeWorkMode = saved.codeWorkMode
            askMode = saved.askMode
            defaultModel = saved.defaultModel
            defaultThinkingLevel = saved.defaultThinkingLevel
            let savedLook = try await APIClient.shared.updateLookAround(
                projectId: projectId,
                enabled: lookAroundEnabled,
                intervalMin: lookAroundIntervalMin,
                focus: lookAroundFocus
            )
            lookAroundEnabled = savedLook.enabled
            lookAroundIntervalMin = max(30, savedLook.intervalMin)
            lookAroundFocus = savedLook.focus
            errorMessage = nil
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func saveCharter() async {
        isSaving = true
        defer { isSaving = false }
        do {
            let saved = try await APIClient.shared.updateBotCharter(
                projectId: projectId, purpose: purpose, howIWork: howIWork, neverRules: neverRules
            )
            charterVersion = saved.version
            errorMessage = nil
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func addFact() async {
        let trimmed = newFact.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        isSaving = true
        defer { isSaving = false }
        do {
            let created = try await APIClient.shared.addBotMemoryFact(projectId: projectId, content: trimmed)
            facts.insert(created, at: 0)
            newFact = ""
            errorMessage = nil
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func forgetFact(_ id: String) async {
        do {
            try await APIClient.shared.forgetBotMemoryFact(projectId: projectId, factId: id)
            facts.removeAll { $0.id == id }
        } catch {
            errorMessage = error.localizedDescription
        }
    }

    private func openTopic(_ slug: String) async {
        do {
            selectedTopic = try await APIClient.shared.botMemoryTopic(projectId: projectId, slug: slug)
        } catch {
            errorMessage = error.localizedDescription
        }
    }
}
