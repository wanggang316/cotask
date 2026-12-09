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
                    Image(systemName: "bubble.left.and.bubble.right")
                        .font(.system(size: 26))
                        .foregroundStyle(Theme.textSecondary)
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
                AgentIconTile(provider: agent?.provider)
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
            .padding(.leading, 6)
            .padding(.trailing, 12)
            .padding(.vertical, 6)
            .background(Theme.panel, in: Capsule())
            .overlay(Capsule().strokeBorder(Theme.border))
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
                            HistoryRow(session: session, current: session.id == currentId)
                        }
                        .listRowBackground(Theme.background)
                        .listRowSeparator(.hidden)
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
                    HStack(spacing: 10) {
                        Text(group.title)
                            .font(.subheadline.weight(.medium))
                            .foregroundStyle(Theme.textSecondary)
                        Rectangle().fill(Theme.border).frame(height: 1)
                    }
                    .textCase(nil)
                }
            }
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
    }
}

private struct HistoryRow: View {
    let session: ChatSession
    let current: Bool

    var body: some View {
        HStack(spacing: 10) {
            if session.hasUnread {
                Circle().fill(Theme.accent).frame(width: 8, height: 8)
                    .accessibilityLabel("Unread")
            }
            Text(session.title.isEmpty ? "Untitled chat" : session.title)
                .font(.body.weight(current ? .semibold : .regular))
                .foregroundStyle(session.hasUnread || current ? Theme.textPrimary : Theme.textSecondary)
                .lineLimit(1)
            Spacer(minLength: 12)
            Text(TimeFormatting.compact(session.updatedAt))
                .font(.subheadline)
                .foregroundStyle(Theme.textSecondary.opacity(0.8))
                .monospacedDigit()
        }
        .padding(.vertical, 6)
        .contentShape(Rectangle())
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
                                .fill(agent.isOnline ? Theme.status(.done) : Theme.textSecondary)
                                .frame(width: 6, height: 6)
                            Text("\(agent.name) · \(agent.provider)")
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
                        EmptyStateView(
                            icon: "cpu",
                            title: agent?.name ?? "Agent",
                            message: "Ask the agent anything. It works on the machine of its owner."
                        )
                    }
                    ForEach(store.messages) { message in
                        MessageBubble(message: message) {
                            if let id = message.taskId { openWork = WorkRef(id: id) }
                        }
                    }
                    if store.pending.isRunning {
                        liveWork
                    } else if store.pending.status == "failed" {
                        Text("The agent could not answer. Try again.")
                            .font(.footnote)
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

    /// The work of the agent while it answers.
    private var liveWork: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                ProgressView().controlSize(.small).tint(Theme.accent)
                Text(store.pending.status == "queued" ? "Waiting for the agent…" : "Working…")
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
            if showTimeline {
                ForEach(store.live) { TurnItem(message: $0) }
            }
        }
        .padding(.trailing, 24)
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

/// The message box of a chat: a capsule field and a round send button that
/// float over the end of the page, with no bar under them. The button fills
/// with the accent once there is something to send, and turns into a stop
/// button while the agent answers.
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
        HStack(alignment: .bottom, spacing: 10) {
            TextField(placeholder, text: $text, axis: .vertical)
                .lineLimit(1...6)
                .textFieldStyle(.plain)
                .font(.body)
                .foregroundStyle(Theme.textPrimary)
                .focused(focused)
                .padding(.horizontal, 18)
                .padding(.vertical, 13)
                .frame(minHeight: 48)
                .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 24, style: .continuous))
                .overlay(RoundedRectangle(cornerRadius: 24, style: .continuous).strokeBorder(Theme.border))
                .shadow(color: .black.opacity(0.08), radius: 10, y: 3)
            button
                .frame(width: 48, height: 48)
                .background(.regularMaterial, in: Circle())
                .overlay(Circle().strokeBorder(Theme.border))
                .shadow(color: .black.opacity(0.08), radius: 10, y: 3)
        }
        .padding(.horizontal, 16)
        .padding(.top, 6)
        .padding(.bottom, 8)
        .composerBackdrop()
    }

    @ViewBuilder
    private var button: some View {
        if running, let onStop {
            Button(action: onStop) {
                Image(systemName: "stop.fill")
                    .font(.system(size: 15, weight: .semibold))
                    .foregroundStyle(Color.white)
                    .frame(width: 48, height: 48)
                    .background(Theme.danger, in: Circle())
            }
            .accessibilityLabel("Stop")
        } else {
            Button(action: onSend) {
                Group {
                    if busy {
                        ProgressView().tint(Color.white)
                    } else {
                        Image(systemName: "arrow.up")
                            .font(.system(size: 19, weight: .semibold))
                            .foregroundStyle(canSend ? Color.white : Theme.textSecondary)
                    }
                }
                .frame(width: 48, height: 48)
                .background(canSend || busy ? Theme.accent : Color.clear, in: Circle())
            }
            .disabled(!canSend)
            .accessibilityLabel("Send")
        }
    }
}

private struct MessageBubble: View {
    let message: ChatMessage
    let onOpenWork: () -> Void

    var body: some View {
        if message.isUser {
            Text(message.content)
                .font(.subheadline)
                .foregroundStyle(Theme.textPrimary)
                .textSelection(.enabled)
                .padding(.horizontal, 12)
                .padding(.vertical, 9)
                .background(Theme.accent.opacity(0.25))
                .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
                .frame(maxWidth: .infinity, alignment: .trailing)
                .padding(.leading, 48)
        } else {
            VStack(alignment: .leading, spacing: 6) {
                if let reason = message.failureReason, !reason.isEmpty, message.content.isEmpty {
                    Text(reason)
                        .font(.footnote)
                        .foregroundStyle(Theme.danger)
                } else {
                    MarkdownText(content: message.content)
                }
                HStack(spacing: 8) {
                    if message.taskId != nil {
                        Button("Show work", action: onOpenWork)
                            .font(.caption2)
                            .tint(Theme.textSecondary)
                    }
                    if let ms = message.elapsedMs {
                        Text(String(format: "%.1fs", Double(ms) / 1000))
                            .font(.caption2)
                            .foregroundStyle(Theme.textSecondary)
                    }
                }
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
            .panel()
            .padding(.trailing, 24)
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
