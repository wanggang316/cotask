import SwiftUI

/// The chat sheet, opened from the chat button of the tab bar. It starts on a
/// new chat each time; the history button lists the earlier chats.
struct ChatSheet: View {
    @Environment(AppStore.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var chat = ChatStore()
    /// The open chat; nil while the chat is new.
    @State private var current: ChatSession?
    @State private var showHistory = false

    private var meId: String? {
        if case .authenticated(let user) = app.phase { return user.id }
        return nil
    }

    var body: some View {
        NavigationStack {
            Group {
                if let session = current {
                    ChatSessionView(session: session, agent: chat.agent(session.agentId)) {
                        _Concurrency.Task { await chat.reloadSessions() }
                    }
                    .id(session.id)
                } else {
                    NewChatView(chat: chat, agents: chat.ownAgents(userId: meId)) { session in
                        current = session
                    }
                    .navigationTitle("New chat")
                    .navigationBarTitleDisplayMode(.inline)
                }
            }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Image(systemName: "xmark") }
                        .accessibilityLabel("Close")
                }
                ToolbarItemGroup(placement: .primaryAction) {
                    if current != nil {
                        Button { current = nil } label: { Image(systemName: "square.and.pencil") }
                            .accessibilityLabel("New chat")
                    }
                    Button { showHistory = true } label: { Image(systemName: "clock.arrow.circlepath") }
                        .accessibilityLabel("History")
                }
            }
            .tint(Theme.textPrimary)
            .sheet(isPresented: $showHistory) {
                ChatHistoryView(chat: chat, currentId: current?.id) { session in
                    current = session
                    showHistory = false
                }
                .presentationDetents([.large])
                .presentationDragIndicator(.visible)
            }
        }
        .task { await chat.load() }
        .onChange(of: chat.sessionExpired) { _, expired in
            if expired { _Concurrency.Task { await app.handleUnauthorized() } }
        }
        // The open chat goes away when it is deleted from the history.
        .onChange(of: chat.sessions) { _, sessions in
            if let id = current?.id, !chat.isLoading, !sessions.contains(where: { $0.id == id }) {
                current = nil
            }
        }
    }
}

/// A new chat: a welcome, the agent to talk to and the first message. The
/// chat is made when the first message is sent.
private struct NewChatView: View {
    let chat: ChatStore
    let agents: [Agent]
    let onStart: (ChatSession) -> Void

    @State private var agentId = ""
    @State private var draft = ""
    @State private var sending = false
    @FocusState private var focused: Bool

    private var agent: Agent? { agents.first { $0.id == agentId } }

    private var canSend: Bool {
        !agentId.isEmpty && !sending && !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()
            ScrollView {
                VStack(spacing: 14) {
                    AgentIconTile(provider: agent?.provider, size: 52, circle: true)
                    Text("Chat with your agent")
                        .font(.title3.weight(.semibold))
                        .foregroundStyle(Theme.textPrimary)
                    if agents.isEmpty && !chat.isLoading {
                        Text("You have no agent. Connect a machine and create an agent on the Agents page.")
                            .font(.subheadline)
                            .foregroundStyle(Theme.textSecondary)
                            .multilineTextAlignment(.center)
                    } else {
                        Text("Ask anything. It works on the machine of its owner.")
                            .font(.subheadline)
                            .foregroundStyle(Theme.textSecondary)
                            .multilineTextAlignment(.center)
                        if !agents.isEmpty { agentPicker }
                        if let agent, !agent.isOnline {
                            SwiftUI.Label("The machine of \(agent.label) is offline.", systemImage: "moon.zzz")
                                .font(.footnote)
                                .foregroundStyle(Theme.textSecondary)
                        }
                    }
                    if let error = chat.errorMessage {
                        ErrorBanner(message: error) { chat.errorMessage = nil }
                    }
                }
                .padding(.horizontal, 24)
                .padding(.top, 56)
                .frame(maxWidth: .infinity)
            }
            .scrollDismissesKeyboard(.interactively)
            .dismissesKeyboardOnTap()
        }
        .safeAreaInset(edge: .bottom) { composer }
        .onAppear(perform: pickAgent)
        .onChange(of: agents) { _, _ in pickAgent() }
        .task {
            try? await _Concurrency.Task.sleep(for: .milliseconds(450))
            focused = true
        }
    }

    private var agentPicker: some View {
        AgentPicker(title: "Agent", agents: agents, selection: $agentId)
            .font(.subheadline.weight(.medium))
            .padding(.leading, 5)
            .padding(.trailing, 12)
            .padding(.vertical, 5)
            .background(Theme.chipFill, in: Capsule())
            .padding(.top, 6)
    }

    private var composer: some View {
        FloatingChatComposer(
            placeholder: "Message \(agent?.label ?? "the agent")…",
            text: $draft,
            focused: $focused,
            canSend: canSend,
            busy: sending,
            onSend: send
        )
    }

    /// The agent to offer first: one whose machine is online.
    private func pickAgent() {
        if agentId.isEmpty || !agents.contains(where: { $0.id == agentId }) {
            agentId = (agents.first { $0.isOnline } ?? agents.first)?.id ?? ""
        }
    }

    private func send() {
        guard canSend else { return }
        sending = true
        let text = draft
        _Concurrency.Task {
            if let session = await chat.start(agentId: agentId, message: text) {
                draft = ""
                onStart(session)
            }
            sending = false
        }
    }
}

/// The earlier chats, newest first, in groups by time.
private struct ChatHistoryView: View {
    let chat: ChatStore
    let currentId: String?
    let onSelect: (ChatSession) -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var renaming: ChatSession?
    @State private var newTitle = ""

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                if chat.sessions.isEmpty && !chat.isLoading {
                    EmptyStateView(
                        icon: "clock.arrow.circlepath",
                        title: "No chats yet",
                        message: "The chats you start appear here."
                    )
                } else {
                    list
                }
            }
            .navigationTitle("History")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Image(systemName: "xmark") }
                        .accessibilityLabel("Close")
                }
            }
            .tint(Theme.textPrimary)
            .refreshable { await chat.reloadSessions() }
            .alert("Rename chat", isPresented: Binding(
                get: { renaming != nil },
                set: { if !$0 { renaming = nil } }
            )) {
                TextField("Title", text: $newTitle)
                Button("Save") {
                    if let session = renaming {
                        let title = newTitle
                        _Concurrency.Task { await chat.rename(session, to: title) }
                    }
                    renaming = nil
                }
                Button("Cancel", role: .cancel) { renaming = nil }
            }
        }
        .task { await chat.reloadSessions() }
    }

    private var list: some View {
        List {
            ForEach(ChatHistoryGroup.group(chat.sessions), id: \.title) { group in
                Section {
                    ForEach(group.sessions) { session in
                        Button { onSelect(session) } label: {
                            HistoryRow(session: session, agent: chat.agent(session.agentId), current: session.id == currentId)
                        }
                        .listRowBackground(session.id == currentId ? Theme.softCard : Theme.background)
                        .listRowSeparator(.hidden)
                        .listRowInsets(EdgeInsets(top: 0, leading: 16, bottom: 0, trailing: 16))
                        .swipeActions(edge: .trailing) {
                            Button(role: .destructive) {
                                _Concurrency.Task { await chat.delete(session) }
                            } label: {
                                SwiftUI.Label("Delete", systemImage: "trash")
                            }
                            Button {
                                newTitle = session.title
                                renaming = session
                            } label: {
                                SwiftUI.Label("Rename", systemImage: "pencil")
                            }
                            .tint(Theme.accent)
                        }
                    }
                } header: {
                    Text(group.title)
                        .font(.footnote.weight(.semibold))
                        .foregroundStyle(Theme.textSecondary)
                        .textCase(nil)
                        .padding(.top, 6)
                }
            }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
    }
}

/// A chat of the history: the mark of its agent, its title, the agent and
/// the time since; a dot when the agent answered since it was read.
private struct HistoryRow: View {
    let session: ChatSession
    let agent: Agent?
    let current: Bool

    var body: some View {
        HStack(spacing: 12) {
            AgentIconTile(provider: agent?.provider, size: 30, circle: true)
            VStack(alignment: .leading, spacing: 2) {
                Text(session.title.isEmpty ? "Untitled chat" : session.title)
                    .font(.subheadline.weight(session.hasUnread || current ? .semibold : .regular))
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1)
                Text([agent?.label, Self.when(session.updatedAt)].compactMap { $0 }.joined(separator: " · "))
                    .font(.footnote)
                    .foregroundStyle(Theme.textSecondary)
                    .lineLimit(1)
            }
            Spacer(minLength: 8)
            if session.hasUnread {
                Circle().fill(Theme.accent).frame(width: 8, height: 8)
                    .accessibilityLabel("Unread")
            }
        }
        .padding(.vertical, 8)
        .contentShape(Rectangle())
    }

    /// When the chat last changed, by calendar day as its group: the time
    /// today, "Yesterday", else the date ("Dec 7").
    static func when(_ string: String) -> String {
        guard let d = DateFormatting.date(from: string) else { return "" }
        let cal = Calendar.current
        if cal.isDateInToday(d) { return d.formatted(date: .omitted, time: .shortened) }
        if cal.isDateInYesterday(d) { return "Yesterday" }
        if cal.isDate(d, equalTo: Date(), toGranularity: .year) {
            return d.formatted(.dateTime.month(.abbreviated).day())
        }
        return d.formatted(date: .abbreviated, time: .omitted)
    }
}

/// The chats of one time group of the history.
struct ChatHistoryGroup {
    let title: String
    let sessions: [ChatSession]

    /// The sessions in groups Today, Yesterday, Previous 7 days, Previous 30
    /// days and Older, newest first; empty groups left out.
    static func group(_ sessions: [ChatSession], now: Date = Date()) -> [ChatHistoryGroup] {
        let cal = Calendar.current
        let today = cal.startOfDay(for: now)
        let titles = ["Today", "Yesterday", "Previous 7 days", "Previous 30 days", "Older"]
        var buckets = Array(repeating: [ChatSession](), count: titles.count)
        let sorted = sessions.sorted { $0.updatedAt > $1.updatedAt }
        for s in sorted {
            let d = DateFormatting.date(from: s.updatedAt) ?? .distantPast
            let days = cal.dateComponents([.day], from: cal.startOfDay(for: d), to: today).day ?? .max
            let i = days <= 0 ? 0 : days == 1 ? 1 : days <= 7 ? 2 : days <= 30 ? 3 : 4
            buckets[i].append(s)
        }
        return zip(titles, buckets).compactMap { $1.isEmpty ? nil : ChatHistoryGroup(title: $0, sessions: $1) }
    }
}

/// A job whose work is open.
private struct WorkRef: Identifiable {
    let id: String
}

/// One conversation with an agent.
struct ChatSessionView: View {
    let session: ChatSession
    let agent: Agent?
    let onChange: () -> Void

    @Environment(AppStore.self) private var app
    @State private var store: ChatSessionStore
    @State private var draft = ""
    /// The end of the messages is on screen.
    @State private var end = ScrollEndState()
    @State private var openWork: WorkRef?
    @FocusState private var composerFocused: Bool
    /// Settings > Chat > Show live timeline.
    @State private var showTimeline = PreferenceKey.chatShowTimeline.defaultValue

    private var meId: String? {
        if case .authenticated(let user) = app.phase { return user.id }
        return nil
    }

    init(session: ChatSession, agent: Agent?, onChange: @escaping () -> Void) {
        self.session = session
        self.agent = agent
        self.onChange = onChange
        _store = State(initialValue: ChatSessionStore(sessionId: session.id))
    }

    var body: some View {
        ZStack {
            Theme.background.ignoresSafeArea()
            if store.isLoading {
                ProgressView().tint(Theme.textSecondary)
            } else {
                messages
            }
        }
        .safeAreaInset(edge: .bottom) {
            VStack(spacing: 8) {
                PendingMessagesView(outbox: store.outbox).padding(.horizontal, 16)
                composer
            }
        }
        .navigationTitle(session.title.isEmpty ? "Untitled chat" : session.title)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if let agent {
                ToolbarItem(placement: .principal) {
                    VStack(spacing: 1) {
                        Text(session.title.isEmpty ? "Untitled chat" : session.title)
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(Theme.textPrimary)
                            .lineLimit(1)
                        HStack(spacing: 4) {
                            AgentIconTile(provider: agent.provider, size: 16, circle: true)
                            Text(store.pending.isRunning ? "\(agent.label) is working" : agent.isOnline ? agent.label : "\(agent.label) · offline")
                        }
                        .font(.caption2)
                        .foregroundStyle(Theme.textSecondary)
                    }
                }
            }
        }
        .task { await store.load(); onChange() }
        .task { await store.listen() }
        .task(id: meId) { if let meId { store.openOutbox(userId: meId) } }
        .task {
            if let prefs = try? await APIClient.shared.settings().preferences {
                showTimeline = prefs[.chatShowTimeline]
            }
        }
        .onChange(of: store.messages.count) { _, _ in onChange() }
        .onChange(of: store.sessionExpired) { _, expired in
            if expired { _Concurrency.Task { await app.handleUnauthorized() } }
        }
        .sheet(item: $openWork) { work in
            TaskWorkSheet(jobId: work.id)
        }
    }

    private var messages: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 14) {
                    if store.messages.isEmpty && !store.pending.isRunning {
                        VStack(spacing: 10) {
                            AgentIconTile(provider: agent?.provider, size: 44, circle: true)
                            Text(agent?.label ?? "Agent")
                                .font(.headline)
                                .foregroundStyle(Theme.textPrimary)
                            Text("Ask the agent anything. It works on the machine of its owner.")
                                .font(.footnote)
                                .foregroundStyle(Theme.textSecondary)
                                .multilineTextAlignment(.center)
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.top, 48)
                    }
                    ForEach(Array(store.messages.enumerated()), id: \.element.id) { index, message in
                        if ConversationTime.shows(message.createdAt, after: index > 0 ? store.messages[index - 1].createdAt : nil) {
                            ConversationTime(time: message.createdAt)
                        }
                        ChatMessageRow(message: message) {
                            if let id = message.taskId { openWork = WorkRef(id: id) }
                        }
                    }
                    if store.pending.isRunning {
                        liveWork
                    } else if store.pending.status == "failed" {
                        HStack(spacing: ActivityStyle.lineSpacing) {
                            Image(systemName: "exclamationmark.circle")
                                .font(.system(size: 13, weight: .medium))
                                .frame(width: ActivityStyle.iconColumn)
                            Text("The agent could not answer. Try again.")
                                .font(.footnote)
                        }
                        .foregroundStyle(Theme.danger)
                    }
                    if let error = store.errorMessage {
                        ErrorBanner(message: error) { store.errorMessage = nil }
                            .padding(.horizontal, -16)
                    }
                    ScrollEndMarker()
                }
                .padding(16)
                .reportsScrollEnd()
            }
            .observesScrollEnd(end)
            .scrollDismissesKeyboard(.interactively)
            .dismissesKeyboardOnTap()
            .scrollToEndButton(end, enabled: !store.messages.isEmpty, proxy: proxy)
            .onChange(of: store.messages.count) { _, _ in
                withAnimation { proxy.scrollTo("end", anchor: .bottom) }
            }
            .onChange(of: store.live.count) { _, _ in
                proxy.scrollTo("end", anchor: .bottom)
            }
            .onAppear { proxy.scrollTo("end", anchor: .bottom) }
        }
    }

    /// The work of the agent while it answers: its steps as they come,
    /// then a line that it works.
    private var liveWork: some View {
        VStack(alignment: .leading, spacing: 10) {
            if showTimeline {
                LiveSteps(messages: store.live)
            }
            WorkingLine(
                provider: agent?.provider,
                text: store.pending.status == "queued"
                    ? "Waiting for the machine of \(agent?.label ?? "the agent")…"
                    : "\(agent?.label ?? "The agent") is working…"
            )
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .contain)
    }

    private var composer: some View {
        FloatingChatComposer(
            placeholder: "Message \(agent?.label ?? "the agent")…",
            text: $draft,
            focused: $composerFocused,
            canSend: canSend,
            running: store.pending.isRunning,
            onSend: {
                if store.send(draft) { draft = "" }
            },
            onStop: { _Concurrency.Task { await store.cancel() } }
        )
    }

    private var canSend: Bool {
        !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !store.isSending
    }
}

/// The message box of a chat: one frosted capsule over the end of the page
/// with the field and a round send button inside it. The button fills with
/// the accent once there is something to send, and turns into a stop button
/// while the agent answers.
struct FloatingChatComposer: View {
    let placeholder: String
    @Binding var text: String
    var focused: FocusState<Bool>.Binding
    let canSend: Bool
    var busy = false
    var running = false
    let onSend: () -> Void
    var onStop: (() -> Void)?

    var body: some View {
        HStack(alignment: .bottom, spacing: 8) {
            ComposerBarField(placeholder: placeholder, text: $text, focused: focused)
                .padding(.leading, 10)
            button
        }
        .padding(ComposerBar.inset)
        .composerCapsule()
        .contentShape(Rectangle())
        .onTapGesture { focused.wrappedValue = true }
        .padding(.horizontal, 16)
        .padding(.top, 6)
        .padding(.bottom, 8)
        .composerBackdrop()
    }

    @ViewBuilder
    private var button: some View {
        if running, let onStop {
            Button(action: onStop) {
                ComposerBarIcon(systemImage: "stop.fill", filled: true, fill: Theme.danger)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Stop")
        } else {
            Button(action: onSend) {
                ComposerBarIcon(systemImage: "arrow.up", filled: canSend || busy, enabled: canSend, busy: busy)
            }
            .buttonStyle(.plain)
            .disabled(!canSend)
            .accessibilityLabel("Send")
        }
    }
}

/// A message of the chat: yours as a bubble on the right, the agent's as
/// its text on the page with how long it worked below.
private struct ChatMessageRow: View {
    let message: ChatMessage
    let onOpenWork: () -> Void

    var body: some View {
        if message.isUser {
            MyBubble(text: message.content)
        } else {
            VStack(alignment: .leading, spacing: 8) {
                if let reason = message.failureReason, !reason.isEmpty, message.content.isEmpty {
                    SwiftUI.Label(reason, systemImage: "exclamationmark.circle")
                        .font(.footnote)
                        .foregroundStyle(Theme.danger)
                } else {
                    MarkdownText(content: message.content, style: ActivityStyle.text)
                }
                if message.taskId != nil || message.elapsedMs != nil {
                    WorkedFooter(elapsedMs: message.elapsedMs, onOpen: message.taskId == nil ? nil : onOpenWork)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

/// The work of one agent task: its thinking, tool calls and text.
struct TaskWorkSheet: View {
    let jobId: String
    @Environment(\.dismiss) private var dismiss
    @State private var messages: [TaskMessage] = []
    @State private var loaded = false

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 10) {
                        if messages.isEmpty {
                            Text(loaded ? "This task has no recorded output." : "Loading…")
                                .font(.footnote)
                                .foregroundStyle(Theme.textSecondary)
                        }
                        ForEach(messages) { TurnItem(message: $0) }
                    }
                    .padding(16)
                }
            }
            .navigationTitle("Work")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Done") { dismiss() }
                }
            }
        }
        .task {
            messages = (try? await APIClient.shared.turnMessages(jobId: jobId)) ?? []
            loaded = true
        }
    }
}

// MARK: - Conversation
//
// The chat and the bot channel are conversations: what you write is a
// tinted bubble on the right; what the agent answers is its text on the
// page, with no box, its steps as quiet lines and how long it worked below.
// They share the colours, marks and type of the issue page; a time shows
// between messages when a while has passed, not on every message.

/// The fill of your bubble: a tint of the accent.
private let myBubbleFill = Color(light: Theme.accent.opacity(0.12), dark: Theme.accent.opacity(0.24))

/// What you wrote: a bubble on the right.
struct MyBubble<Extra: View>: View {
    let text: String
    @ViewBuilder var extra: Extra

    var body: some View {
        content
            .frame(maxWidth: .infinity, alignment: .trailing)
            .padding(.leading, 48)
    }

    var content: some View {
        VStack(alignment: .trailing, spacing: 6) {
            if !text.isEmpty {
                Text(text)
                    .font(.subheadline)
                    .foregroundStyle(Theme.textPrimary)
                    .textSelection(.enabled)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                    .background(myBubbleFill, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
            }
            extra
        }
    }
}

extension MyBubble where Extra == EmptyView {
    init(text: String) {
        self.text = text
        self.extra = EmptyView()
    }
}

/// What another person wrote: their avatar and name, then a bubble on the left.
struct PersonBubble<Extra: View>: View {
    let name: String
    let avatarUrl: String?
    let text: String
    @ViewBuilder var extra: Extra

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                UserAvatar(name: name, avatarUrl: avatarUrl, size: 18)
                Text(name)
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(Theme.textPrimary)
            }
            if !text.isEmpty {
                Text(text)
                    .font(.subheadline)
                    .foregroundStyle(Theme.textPrimary)
                    .textSelection(.enabled)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                    .background(Theme.softCard, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
            }
            extra
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.trailing, 48)
    }
}

/// A step of the agent while it works, as a quiet line: an icon and what it
/// does.
struct AgentStepLine: View {
    let icon: String
    let text: String

    var body: some View {
        HStack(spacing: ActivityStyle.lineSpacing) {
            Image(systemName: icon)
                .font(.system(size: 13, weight: .medium))
                .frame(width: ActivityStyle.iconColumn)
            Text(text).lineLimit(1)
            Spacer(minLength: 0)
        }
        .font(.footnote)
        .foregroundStyle(Theme.textSecondary)
    }
}

/// The steps of a turn so far, for the answer to come: the text as it is
/// written, each tool call as a line.
struct LiveSteps: View {
    let messages: [TaskMessage]

    var body: some View {
        ForEach(messages) { m in
            switch m.type {
            case "text":
                MarkdownText(content: m.content, style: ActivityStyle.text)
            case "tool_use":
                AgentStepLine(icon: "terminal", text: [m.tool, Self.summary(m.input?.text ?? "")]
                    .filter { !$0.isEmpty }.joined(separator: "  "))
            case "error":
                AgentStepLine(icon: "exclamationmark.circle", text: m.content)
            default:
                EmptyView()
            }
        }
    }

    static func summary(_ text: String) -> String {
        String((text.split(separator: "\n", maxSplits: 1).first.map(String.init) ?? "").prefix(80))
    }
}

/// That the agent works: a spinner and a short line.
struct WorkingLine: View {
    let provider: String?
    let text: String

    var body: some View {
        HStack(spacing: ActivityStyle.lineSpacing) {
            AgentIconTile(provider: provider, size: ActivityStyle.lineAvatar, circle: true)
                .frame(width: ActivityStyle.iconColumn)
            Text(text)
                .font(.footnote)
                .foregroundStyle(Theme.textSecondary)
            ProgressView().controlSize(.small)
        }
    }
}

/// The time between two messages, centred, when a while has passed:
/// "Today 14:05", "Yesterday 09:12", "Dec 7 19:10".
struct ConversationTime: View {
    let time: String

    var body: some View {
        Text(Self.label(time))
            .font(.caption)
            .foregroundStyle(Theme.textSecondary.opacity(0.8))
            .frame(maxWidth: .infinity)
            .padding(.vertical, 2)
            .accessibilityLabel(TimeFormatting.full(time))
    }

    static func label(_ string: String) -> String {
        guard let d = DateFormatting.date(from: string) else { return "" }
        let cal = Calendar.current
        let clock = d.formatted(date: .omitted, time: .shortened)
        if cal.isDateInToday(d) { return "Today " + clock }
        if cal.isDateInYesterday(d) { return "Yesterday " + clock }
        if cal.isDate(d, equalTo: Date(), toGranularity: .year) {
            return d.formatted(.dateTime.month(.abbreviated).day()) + " " + clock
        }
        return d.formatted(date: .abbreviated, time: .shortened)
    }

    /// Whether a time goes above a message: the first one, or 30 minutes
    /// or more after the one before.
    static func shows(_ time: String, after previous: String?) -> Bool {
        guard let previous else { return true }
        guard let a = DateFormatting.date(from: previous), let b = DateFormatting.date(from: time) else { return false }
        return b.timeIntervalSince(a) >= 30 * 60
    }
}

/// How long the agent worked on an answer: "Worked 1m 33s ›"; a tap opens
/// the work.
struct WorkedFooter: View {
    let elapsedMs: Int?
    let onOpen: (() -> Void)?

    var body: some View {
        Button {
            onOpen?()
        } label: {
            HStack(spacing: 4) {
                Text(elapsedMs.map { "Worked " + Self.duration($0) } ?? "Show work")
                if onOpen != nil {
                    Image(systemName: "chevron.right")
                        .font(.caption2.weight(.semibold))
                }
            }
            .font(.footnote)
            .foregroundStyle(Theme.textSecondary)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(onOpen == nil)
    }

    /// "8.2s", "1m 33s".
    static func duration(_ ms: Int) -> String {
        let seconds = Double(ms) / 1000
        if seconds < 60 { return String(format: "%.1fs", seconds) }
        let whole = Int(seconds.rounded())
        return "\(whole / 60)m \(whole % 60)s"
    }
}

/// A question of the agent with options, as a card in the conversation:
/// the question on top, each option as a row. While the agent waits, a tap
/// answers; once answered, the chosen row has a check and the card says so.
struct ChoiceCard: View {
    let title: String
    let options: [String]
    let recommended: Int
    /// The option that was chosen, if any.
    let chosen: Int?
    let enabled: Bool
    let onChoose: (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title)
                .font(.subheadline)
                .foregroundStyle(Theme.textSecondary)
                .padding(.horizontal, 6)
                .padding(.top, 4)
            ForEach(Array(options.enumerated()), id: \.offset) { index, option in
                Button {
                    onChoose(option)
                } label: {
                    HStack(spacing: 10) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(option)
                                .font(.subheadline.weight(.semibold))
                                .foregroundStyle(Theme.textPrimary)
                                .multilineTextAlignment(.leading)
                            if index == recommended {
                                Text("Recommended")
                                    .font(.footnote)
                                    .foregroundStyle(Theme.textSecondary)
                            }
                        }
                        Spacer(minLength: 8)
                        if chosen == index {
                            Image(systemName: "checkmark")
                                .font(.body.weight(.semibold))
                                .foregroundStyle(Theme.textPrimary)
                        }
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(
                        chosen == index ? Theme.chipFill : (chosen == nil ? Theme.chipFill.opacity(0.6) : Color.clear),
                        in: RoundedRectangle(cornerRadius: 16, style: .continuous)
                    )
                    .contentShape(RoundedRectangle(cornerRadius: 16))
                }
                .buttonStyle(.plain)
                .disabled(!enabled || chosen != nil)
                .accessibilityAddTraits(chosen == index ? .isSelected : [])
            }
            if chosen != nil {
                Text("Selected")
                    .font(.footnote)
                    .foregroundStyle(Theme.textSecondary)
                    .padding(.horizontal, 6)
                    .padding(.bottom, 2)
            }
        }
        .padding(8)
        .background(Theme.softCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
    }
}

/// Multi-question structured decision card supporting single-select,
/// multi-select, recommended hints, and per-question answer persistence.
struct StructuredAskCard: View {
    let title: String
    let questions: [StructuredQuestion]
    let enabled: Bool
    let onSubmit: ([QuestionAnswerInput]) -> Void

    @State private var draft: [String: [String]] = [:]
    @State private var customText: [String: String] = [:]

    private var allAnswered: Bool {
        questions.allSatisfy { !$0.answer.isEmpty }
    }

    private var needsSubmitButton: Bool {
        !allAnswered && (questions.count > 1 || questions.contains { $0.multi || $0.options.isEmpty })
    }

    private var hasDraft: Bool {
        questions.contains { q in
            guard q.answer.isEmpty else { return false }
            let picked = draft[q.id] ?? []
            let extra = (customText[q.id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return !picked.isEmpty || !extra.isEmpty
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(title)
                .font(.subheadline)
                .foregroundStyle(Theme.textSecondary)
                .padding(.horizontal, 6)
                .padding(.top, 4)

            ForEach(questions) { q in
                let answered = !q.answer.isEmpty
                let selected = answered ? q.answer : (draft[q.id] ?? [])
                VStack(alignment: .leading, spacing: 6) {
                    if !q.question.isEmpty {
                        HStack(spacing: 4) {
                            Text(q.question)
                                .font(.subheadline.weight(.medium))
                                .foregroundStyle(Theme.textPrimary)
                            if q.multi {
                                Text("(multi-select)")
                                    .font(.caption)
                                    .foregroundStyle(Theme.textSecondary)
                            }
                        }
                        .padding(.horizontal, 6)
                    }
                    ForEach(Array(q.options.enumerated()), id: \.offset) { idx, opt in
                        let isSelected = selected.contains(opt)
                        Button {
                            toggle(question: q, option: opt)
                        } label: {
                            HStack(spacing: 10) {
                                if q.multi {
                                    Image(systemName: isSelected ? "checkmark.square.fill" : "square")
                                        .foregroundStyle(isSelected ? Theme.accent : Theme.textSecondary)
                                }
                                VStack(alignment: .leading, spacing: 2) {
                                    Text(opt)
                                        .font(.subheadline.weight(.semibold))
                                        .foregroundStyle(Theme.textPrimary)
                                        .multilineTextAlignment(.leading)
                                    if idx == q.recommended {
                                        Text("Recommended")
                                            .font(.footnote)
                                            .foregroundStyle(Theme.textSecondary)
                                    }
                                }
                                Spacer(minLength: 8)
                                if !q.multi && isSelected {
                                    Image(systemName: "checkmark")
                                        .font(.body.weight(.semibold))
                                        .foregroundStyle(Theme.textPrimary)
                                }
                            }
                            .padding(.horizontal, 14)
                            .padding(.vertical, 10)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .background(
                                isSelected ? Theme.chipFill : (answered ? Color.clear : Theme.chipFill.opacity(0.6)),
                                in: RoundedRectangle(cornerRadius: 14, style: .continuous)
                            )
                        }
                        .buttonStyle(.plain)
                        .disabled(!enabled || answered)
                    }
                    if !answered && enabled && q.options.isEmpty {
                        TextField("Type your answer…", text: Binding(
                            get: { customText[q.id] ?? "" },
                            set: { customText[q.id] = $0 }
                        ))
                        .textFieldStyle(.roundedBorder)
                        .padding(.horizontal, 6)
                    }
                    if answered {
                        Text("Answered: \(q.answer.joined(separator: ", "))")
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                            .padding(.horizontal, 6)
                    }
                }
            }

            if needsSubmitButton && enabled {
                HStack {
                    Spacer()
                    Button("Submit answers") {
                        submit()
                    }
                    .buttonStyle(.borderedProminent)
                    .controlSize(.small)
                    .disabled(!hasDraft)
                }
                .padding(.horizontal, 6)
                .padding(.bottom, 2)
            }
        }
        .padding(8)
        .background(Theme.softCard, in: RoundedRectangle(cornerRadius: 22, style: .continuous))
    }

    private func toggle(question q: StructuredQuestion, option: String) {
        guard enabled, q.answer.isEmpty else { return }
        if !q.multi && questions.count == 1 {
            onSubmit([QuestionAnswerInput(questionId: q.id, values: [option])])
            return
        }
        var cur = draft[q.id] ?? []
        if q.multi {
            if let idx = cur.firstIndex(of: option) {
                cur.remove(at: idx)
            } else {
                cur.append(option)
            }
        } else {
            cur = [option]
        }
        draft[q.id] = cur
    }

    private func submit() {
        var answers: [QuestionAnswerInput] = []
        for q in questions where q.answer.isEmpty {
            var vals = draft[q.id] ?? []
            let extra = (customText[q.id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !extra.isEmpty { vals.append(extra) }
            if !vals.isEmpty {
                answers.append(QuestionAnswerInput(questionId: q.id, values: vals))
            }
        }
        if !answers.isEmpty { onSubmit(answers) }
    }
}
