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
                    AgentMark(role: "agent", provider: agent?.provider ?? "", size: 52)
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
                            SwiftUI.Label("The machine of \(agent.name) is offline.", systemImage: "moon.zzz")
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
        Menu {
            ForEach(agents) { a in
                Button { agentId = a.id } label: {
                    if a.id == agentId { SwiftUI.Label(a.label, systemImage: "checkmark") } else { Text(a.label) }
                }
            }
        } label: {
            HStack(spacing: 8) {
                AgentMark(role: "agent", provider: agent?.provider ?? "", size: 24)
                Text(agent?.name ?? "Agent")
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(Theme.textPrimary)
                Circle()
                    .fill(agent?.isOnline == true ? Theme.success : Theme.textSecondary.opacity(0.5))
                    .frame(width: 7, height: 7)
                Image(systemName: "chevron.up.chevron.down")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(Theme.textSecondary)
            }
            .padding(.leading, 5)
            .padding(.trailing, 12)
            .padding(.vertical, 5)
            .background(Theme.chipFill, in: Capsule())
        }
        .padding(.top, 6)
    }

    private var composer: some View {
        FloatingChatComposer(
            placeholder: "Message \(agent?.name ?? "the agent")…",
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
            AgentMark(role: "agent", provider: agent?.provider ?? "", size: 30)
            VStack(alignment: .leading, spacing: 2) {
                Text(session.title.isEmpty ? "Untitled chat" : session.title)
                    .font(.subheadline.weight(session.hasUnread || current ? .semibold : .regular))
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1)
                Text([agent?.name, Self.when(session.updatedAt)].compactMap { $0 }.joined(separator: " · "))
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
        .safeAreaInset(edge: .bottom) { composer }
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
                            Circle()
                                .fill(agent.isOnline ? Theme.success : Theme.textSecondary.opacity(0.5))
                                .frame(width: 6, height: 6)
                            Text(store.pending.isRunning ? "\(agent.name) is working" : agent.isOnline ? agent.name : "\(agent.name) · offline")
                        }
                        .font(.caption2)
                        .foregroundStyle(Theme.textSecondary)
                    }
                }
            }
        }
        .task { await store.load(); onChange() }
        .task { await store.listen() }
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
                            AgentMark(role: "agent", provider: agent?.provider ?? "", size: 44)
                            Text(agent?.name ?? "Agent")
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
                    ForEach(store.messages) { message in
                        ChatMessageCard(message: message, agent: agent, me: me) {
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

    private var me: User? {
        if case .authenticated(let user) = app.phase { return user }
        return nil
    }

    /// The work of the agent while it answers, as the card of its reply to
    /// come: its mark, its name, what it does, then its steps.
    private var liveWork: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                AgentMark(role: "agent", provider: agent?.provider ?? "", size: ActivityStyle.avatar)
                Text(agent?.name ?? "Agent")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(Theme.textPrimary)
                Text(store.pending.status == "queued" ? "is waiting for its machine" : "is working")
                    .font(.footnote)
                    .foregroundStyle(Theme.accent)
                Spacer(minLength: 0)
                ProgressView().controlSize(.small)
            }
            if showTimeline, !store.live.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(store.live) { TurnItem(message: $0) }
                }
            }
        }
        .padding(ActivityStyle.padding)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Theme.softCard, in: RoundedRectangle(cornerRadius: ActivityStyle.radius, style: .continuous))
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(agent?.name ?? "The agent") is working")
    }

    private var composer: some View {
        FloatingChatComposer(
            placeholder: "Message \(agent?.name ?? "the agent")…",
            text: $draft,
            focused: $composerFocused,
            canSend: canSend,
            running: store.pending.isRunning,
            onSend: {
                let text = draft
                _Concurrency.Task {
                    if await store.send(text) { draft = "" }
                }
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

/// A message of the chat, as a card of the activity of an issue: the
/// avatar or the mark of the agent, the name, the time since; then the
/// text. A reply of the agent ends with how long it took and a link to its
/// work.
private struct ChatMessageCard: View {
    let message: ChatMessage
    let agent: Agent?
    let me: User?
    let onOpenWork: () -> Void

    var body: some View {
        if message.isUser {
            ActivityCard(time: message.createdAt) {
                UserAvatar(name: me?.name ?? "You", avatarUrl: me?.avatarUrl, size: ActivityStyle.avatar)
            } name: {
                Text("You")
            } detail: {
                EmptyView()
            } content: {
                Text(message.content)
                    .font(.subheadline)
                    .foregroundStyle(Theme.textPrimary)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        } else {
            ActivityCard(time: message.createdAt) {
                AgentMark(role: "agent", provider: agent?.provider ?? "", size: ActivityStyle.avatar)
            } name: {
                Text(agent?.name ?? "Agent")
            } detail: {
                EmptyView()
            } content: {
                VStack(alignment: .leading, spacing: 10) {
                    if let reason = message.failureReason, !reason.isEmpty, message.content.isEmpty {
                        SwiftUI.Label(reason, systemImage: "exclamationmark.circle")
                            .font(.footnote)
                            .foregroundStyle(Theme.danger)
                    } else {
                        MarkdownText(content: message.content, style: ActivityStyle.text)
                    }
                    if message.taskId != nil || message.elapsedMs != nil {
                        footer
                    }
                }
            }
        }
    }

    /// How long the answer took, and a link to the work behind it.
    private var footer: some View {
        Button(action: onOpenWork) {
            HStack(spacing: 4) {
                Image(systemName: "clock")
                    .font(.caption2)
                Text(message.elapsedMs.map { "Worked " + Self.duration($0) } ?? "Show work")
                if message.taskId != nil {
                    Image(systemName: "chevron.right")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(Theme.textSecondary.opacity(0.6))
                }
            }
            .font(.footnote)
            .foregroundStyle(Theme.textSecondary)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(message.taskId == nil)
        .accessibilityLabel(message.taskId == nil ? "Time" : "Show work")
    }

    /// "8.2s", "1m 12s".
    static func duration(_ ms: Int) -> String {
        let seconds = Double(ms) / 1000
        if seconds < 60 { return String(format: "%.1fs", seconds) }
        let whole = Int(seconds.rounded())
        return "\(whole / 60)m \(whole % 60)s"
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
