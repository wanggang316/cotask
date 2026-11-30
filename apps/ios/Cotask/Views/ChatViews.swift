import SwiftUI

/// The chats of the user with the user's agents.
struct ChatListView: View {
    @Environment(AppStore.self) private var app
    @State private var chat = ChatStore()
    @State private var creating = false
    @State private var path: [ChatSession] = []
    @State private var renaming: ChatSession?
    @State private var newTitle = ""

    private var meId: String? {
        if case .authenticated(let user) = app.phase { return user.id }
        return nil
    }

    var body: some View {
        NavigationStack(path: $path) {
            ZStack {
                Theme.background.ignoresSafeArea()
                if chat.sessions.isEmpty && !chat.isLoading {
                    EmptyStateView(
                        icon: "bubble.left.and.bubble.right",
                        title: "No chats",
                        message: "Start a chat with one of your agents."
                    )
                } else {
                    list
                }
            }
            .navigationTitle("Chat")
            .toolbarBackground(Theme.surface, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    Button {
                        creating = true
                    } label: {
                        Image(systemName: "square.and.pencil")
                    }
                    .accessibilityLabel("New chat")
                }
            }
            .navigationDestination(for: ChatSession.self) { session in
                ChatSessionView(session: session, agent: chat.agent(session.agentId)) {
                    _Concurrency.Task { await chat.reloadSessions() }
                }
            }
            .sheet(isPresented: $creating) {
                NewChatSheet(agents: chat.ownAgents(userId: meId)) { agentId, title in
                    if let session = await chat.create(agentId: agentId, title: title) {
                        creating = false
                        path.append(session)
                    }
                }
            }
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
            .task { await chat.load() }
            .refreshable { await chat.load() }
            .onChange(of: chat.sessionExpired) { _, expired in
                if expired { _Concurrency.Task { await app.handleUnauthorized() } }
            }
        }
    }

    private var list: some View {
        List {
            if let error = chat.errorMessage {
                ErrorBanner(message: error) { chat.errorMessage = nil }
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
            }
            ForEach(chat.sessions) { session in
                NavigationLink(value: session) {
                    SessionRow(session: session, agent: chat.agent(session.agentId))
                }
                .listRowBackground(Theme.background)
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
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
    }
}

private struct SessionRow: View {
    let session: ChatSession
    let agent: Agent?

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "cpu")
                .foregroundStyle(Theme.accent)
                .frame(width: 28, height: 28)
                .background(Theme.accent.opacity(0.12))
                .clipShape(RoundedRectangle(cornerRadius: 7, style: .continuous))
            VStack(alignment: .leading, spacing: 3) {
                Text(session.title.isEmpty ? "Untitled chat" : session.title)
                    .font(.callout.weight(session.hasUnread ? .semibold : .regular))
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1)
                Text([agent?.name, TimeFormatting.short(session.updatedAt)].compactMap { $0 }.joined(separator: " · "))
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
                    .lineLimit(1)
            }
            Spacer(minLength: 0)
            if session.hasUnread {
                Circle().fill(Theme.accent).frame(width: 8, height: 8)
                    .accessibilityLabel("Unread")
            }
        }
        .padding(.vertical, 4)
    }
}

/// Starts a chat with an agent of the user.
private struct NewChatSheet: View {
    let agents: [Agent]
    let onCreate: (String, String) async -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var agentId = ""
    @State private var title = ""
    @State private var submitting = false

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                VStack(alignment: .leading, spacing: 16) {
                    if agents.isEmpty {
                        Text("You have no agent. Connect a machine and create an agent on the Agents page of the web app.")
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                    } else {
                        FieldLabel("Agent")
                        Picker("Agent", selection: $agentId) {
                            ForEach(agents) { Text($0.label).tag($0.id) }
                        }
                        .pickerStyle(.menu)
                        .tint(Theme.textPrimary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(8)
                        .panel()

                        FieldLabel("Title")
                        TextField("", text: $title, prompt: Text("Optional").foregroundColor(Theme.textSecondary.opacity(0.6)))
                            .foregroundStyle(Theme.textPrimary)
                            .padding(12)
                            .panel()
                    }
                    Spacer()
                }
                .padding(16)
            }
            .navigationTitle("New chat")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Start") {
                        submitting = true
                        _Concurrency.Task {
                            await onCreate(agentId, title.trimmingCharacters(in: .whitespacesAndNewlines))
                            submitting = false
                        }
                    }
                    .disabled(agentId.isEmpty || submitting)
                }
            }
            .onAppear {
                // The agent to offer first: one whose machine is online.
                if agentId.isEmpty {
                    agentId = (agents.first { $0.isOnline } ?? agents.first)?.id ?? ""
                }
            }
        }
        .presentationDetents([.medium])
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
    @State private var openWork: WorkRef?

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
        .toolbarBackground(Theme.surface, for: .navigationBar)
        .toolbarBackground(.visible, for: .navigationBar)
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
                            .foregroundStyle(Color(hex: "#E5675A"))
                    }
                    if let error = store.errorMessage {
                        ErrorBanner(message: error) { store.errorMessage = nil }
                            .padding(.horizontal, -16)
                    }
                    Color.clear.frame(height: 1).id("end")
                }
                .padding(16)
            }
            .scrollDismissesKeyboard(.interactively)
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
            ForEach(store.live) { TurnItem(message: $0) }
        }
        .padding(.trailing, 24)
    }

    private var composer: some View {
        HStack(alignment: .bottom, spacing: 8) {
            TextField("Message \(agent?.name ?? "the agent")…", text: $draft, axis: .vertical)
                .lineLimit(1...6)
                .textFieldStyle(.plain)
                .foregroundStyle(Theme.textPrimary)
                .padding(.vertical, 8)
            if store.pending.isRunning {
                Button {
                    _Concurrency.Task { await store.cancel() }
                } label: {
                    Image(systemName: "stop.circle.fill")
                        .font(.system(size: 28))
                        .foregroundStyle(Color(hex: "#E5675A"))
                }
                .accessibilityLabel("Stop")
            } else {
                Button {
                    let text = draft
                    _Concurrency.Task {
                        if await store.send(text) { draft = "" }
                    }
                } label: {
                    Image(systemName: "arrow.up.circle.fill")
                        .font(.system(size: 28))
                        .foregroundStyle(canSend ? Theme.accent : Theme.textSecondary.opacity(0.4))
                }
                .disabled(!canSend)
                .accessibilityLabel("Send")
            }
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 4)
        .panel()
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .background(Theme.surface)
    }

    private var canSend: Bool {
        !draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !store.isSending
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
                        .foregroundStyle(Color(hex: "#E5675A"))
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
