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

    private var timeline: some View {
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 12) {
                    if store.events.isEmpty {
                        Text("Nothing happened in this channel yet. Ask the bot to plan the work, create issues, or report on the project.")
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                    }
                    ForEach(store.events) { event in
                        row(event).id(event.seq)
                    }
                    if let lines = store.workingLines {
                        WorkingBubble(name: botName, lines: lines).id(Self.bubbleID)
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
            .onChange(of: store.events.last?.seq) { _, _ in scrollToEnd(proxy, animated: true) }
            .onChange(of: store.workingLines) { _, _ in scrollToEnd(proxy, animated: true) }
        }
    }

    /// The scroll id of the loading bubble; the seqs of events are positive.
    private static let bubbleID = -1

    private func scrollToEnd(_ proxy: ScrollViewProxy, animated: Bool) {
        guard let last = store.workingLines != nil ? Self.bubbleID : store.events.last?.seq else { return }
        if animated {
            withAnimation { proxy.scrollTo(last, anchor: .bottom) }
        } else {
            proxy.scrollTo(last, anchor: .bottom)
        }
    }

    @ViewBuilder
    private func row(_ event: ChannelEvent) -> some View {
        let p = event.payload
        switch event.type {
        case "message":
            if p.str("by") == "bot" {
                botMessage(event)
            } else if p.str("userId") == meId {
                myMessage(event)
            } else {
                personMessage(event)
            }
        case "notice":
            ChannelLine(icon: "exclamationmark.circle", text: p.str("text"), time: event.createdAt)
        case "schedule":
            ChannelLine(icon: "clock", text: "Schedule: \(p.str("text"))", time: event.createdAt)
        case "action":
            ChannelLine(icon: "wrench.and.screwdriver", text: "\(botName) \(p.str("text"))", time: event.createdAt)
        case "quiet":
            ChannelLine(icon: "checkmark", text: "\(botName) had nothing to do.", time: event.createdAt)
        case "turn_started":
            ChannelLine(icon: "sparkles", text: "\(botName) started a turn", time: event.createdAt)
        case "bot_status":
            ChannelLine(
                icon: p.str("status") == "failed" ? "exclamationmark.triangle" : "pause.circle",
                text: p.str("text").isEmpty ? "The bot is \(p.str("status"))." : p.str("text"),
                time: event.createdAt,
                danger: p.str("status") == "failed"
            )
        case "proposal":
            ProposalCard(event: event, botName: botName, canDecide: app.canManageTeam, store: store)
        default:
            EmptyView()
        }
    }

    private func botMessage(_ event: ChannelEvent) -> some View {
        let p = event.payload
        let ask: String? = switch p.str("status") {
        case "stopped": "Stopped"
        case "waiting": "asks you"
        case "escalate": "needs you"
        default: nil
        }
        let options = p.strings("options")
        let recommended = p.int("recommended")
        return VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 5) {
                Circle().fill(Theme.accent).frame(width: 6, height: 6)
                Text(botName).foregroundStyle(Theme.textPrimary)
                Text("Bot").foregroundStyle(Theme.textSecondary)
                if let ask {
                    Text(ask).foregroundStyle(Theme.warmAccent)
                }
            }
            .font(.caption2.weight(.medium))
            .padding(.leading, 4)
            VStack(alignment: .leading, spacing: 6) {
                MarkdownText(content: p.str("text"))
                ForEach(Array(options.enumerated()), id: \.offset) { index, option in
                    HStack(spacing: 6) {
                        Text("\(index + 1). \(option)")
                            .foregroundStyle(Theme.textSecondary)
                        if index == recommended {
                            Text("recommended").foregroundStyle(Theme.accent)
                        }
                    }
                    .font(.footnote)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
            .panel()
            ChannelTime(event.createdAt).padding(.leading, 4)
        }
        .padding(.trailing, 24)
    }

    private func myMessage(_ event: ChannelEvent) -> some View {
        VStack(alignment: .trailing, spacing: 4) {
            if !event.payload.str("text").isEmpty {
                Text(event.payload.str("text"))
                    .font(.subheadline)
                    .foregroundStyle(Theme.textPrimary)
                    .textSelection(.enabled)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 9)
                    .background(Theme.accent.opacity(0.25))
                    .clipShape(RoundedRectangle(cornerRadius: 14, style: .continuous))
            }
            messageFiles(event.files, trailing: true)
            ChannelTime(event.createdAt).padding(.trailing, 4)
        }
        .frame(maxWidth: .infinity, alignment: .trailing)
        .padding(.leading, 48)
    }

    private func personMessage(_ event: ChannelEvent) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(event.author.isEmpty ? "A person" : event.author)
                .font(.caption2.weight(.medium))
                .foregroundStyle(Theme.textPrimary)
                .padding(.leading, 4)
            if !event.payload.str("text").isEmpty {
                Text(event.payload.str("text"))
                    .font(.subheadline)
                    .foregroundStyle(Theme.textPrimary)
                    .textSelection(.enabled)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 9)
                    .panel()
            }
            messageFiles(event.files, trailing: false)
            ChannelTime(event.createdAt).padding(.leading, 4)
        }
        .padding(.trailing, 48)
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
                            AttachmentThumbnail(source: ImageSource(file), maxHeight: 180)
                        } else {
                            HStack(spacing: 8) {
                                Image(systemName: fileIcon(file.contentType))
                                    .foregroundStyle(Theme.textSecondary)
                                Text(file.name).lineLimit(1).truncationMode(.middle)
                                Text(ByteFormatting.string(file.size))
                                    .foregroundStyle(Theme.textSecondary)
                            }
                            .font(.footnote)
                            .foregroundStyle(Theme.textPrimary)
                            .padding(.horizontal, 12)
                            .padding(.vertical, 8)
                            .panel()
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
                        RoundedRectangle(cornerRadius: 12)
                            .strokeBorder(Theme.border, style: StrokeStyle(lineWidth: 1, dash: [4]))
                    )
            } else {
                composer
            }
        }
        .padding(.horizontal, 12)
        .padding(.top, 8)
        .padding(.bottom, 8)
        .composerBackdrop()
    }

    /// The question that the bot waits on. An option answers it as a message.
    private func askCard(_ ask: ProjectBotAsk) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(ask.status == "escalate" ? "The bot needs your decision" : "The bot asks you")
                .font(.caption.weight(.semibold))
                .foregroundStyle(Theme.warmAccent)
            if ask.options.isEmpty {
                Text("Reply in the box below.")
                    .font(.footnote)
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
        .panel()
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

    /// The composer is a capsule until it is used; then it is a card with
    /// the text on top and its buttons in a row below.
    private var composerExpanded: Bool {
        composerFocused || !draft.isEmpty || !files.isEmpty
    }

    private var composer: some View {
        let expanded = composerExpanded
        return VStack(alignment: .leading, spacing: 10) {
            if !files.isEmpty {
                PendingFilesList(files: files, disabled: store.isPosting) { file in
                    files.removeAll { $0.id == file.id }
                }
                .padding(.top, 4)
            }
            HStack(alignment: .center, spacing: 10) {
                if !expanded { attachButton }
                TextField("Write to the bot…", text: $draft, axis: .vertical)
                    .lineLimit(expanded ? 1...8 : 1...1)
                    .textFieldStyle(.plain)
                    .font(.body)
                    .foregroundStyle(Theme.textPrimary)
                    .focused($composerFocused)
                    .padding(.vertical, expanded ? 4 : 0)
                    .padding(.horizontal, expanded ? 6 : 0)
                if !expanded { sendButton }
            }
            if expanded {
                HStack(spacing: 10) {
                    attachButton
                    Spacer(minLength: 0)
                    sendButton
                }
            }
        }
        .padding(expanded ? 10 : 6)
        .background {
            RoundedRectangle(cornerRadius: expanded ? 24 : 26, style: .continuous)
                .fill(.ultraThinMaterial)
                .overlay(
                    RoundedRectangle(cornerRadius: expanded ? 24 : 26, style: .continuous)
                        .fill(Theme.panel.opacity(0.55))
                )
                .overlay(
                    RoundedRectangle(cornerRadius: expanded ? 24 : 26, style: .continuous)
                        .strokeBorder(Theme.border, lineWidth: 1)
                )
                .shadow(color: .black.opacity(0.12), radius: 10, y: 4)
        }
        .contentShape(Rectangle())
        .onTapGesture { composerFocused = true }
        .animation(.snappy(duration: 0.25), value: expanded)
    }

    /// A round button of the composer.
    private func composerCircle(_ systemName: String, fill: Color, tint: Color) -> some View {
        Image(systemName: systemName)
            .font(.system(size: 17, weight: .semibold))
            .foregroundStyle(tint)
            .frame(width: 40, height: 40)
            .background(Circle().fill(fill))
    }

    private var attachButton: some View {
        AttachmentMenu(
            disabled: store.isPosting,
            onPick: { files.append(contentsOf: $0) },
            onError: { store.errorMessage = $0 }
        ) {
            composerCircle("plus", fill: Theme.textPrimary.opacity(0.08), tint: Theme.textPrimary)
        }
        .accessibilityLabel("Attach files")
    }

    @ViewBuilder
    private var sendButton: some View {
        if !hasInput, store.bot?.working == true, let jobId = store.bot?.jobId {
            Button {
                _Concurrency.Task { await store.stop(jobId: jobId) }
            } label: {
                composerCircle("stop.fill", fill: Theme.accent, tint: .white)
            }
            .buttonStyle(.plain)
            .disabled(store.isStopping)
            .accessibilityLabel("Stop turn")
        } else if store.isUploading {
            ProgressView()
                .tint(Theme.textSecondary)
                .frame(width: 40, height: 40)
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
                composerCircle(
                    "arrow.up",
                    fill: canSend ? Theme.accent : Theme.textPrimary.opacity(0.08),
                    tint: canSend ? .white : Theme.textSecondary.opacity(0.6)
                )
            }
            .buttonStyle(.plain)
            .disabled(!canSend)
            .accessibilityLabel("Send")
        }
    }
}

/// A change of the settings that the bot proposes. An owner or an admin
/// applies it, and the change runs with the role of that person.
private struct ProposalCard: View {
    let event: ChannelEvent
    let botName: String
    let canDecide: Bool
    let store: ChannelStore

    var body: some View {
        let p = event.payload
        let status = p.str("status")
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                Image(systemName: "lightbulb")
                    .foregroundStyle(Theme.warmAccent)
                Text("\(botName) proposes a change")
                    .foregroundStyle(Theme.textPrimary)
                Spacer(minLength: 4)
                ChannelTime(event.createdAt)
            }
            .font(.caption.weight(.medium))
            Text(capitalized(p.str("summary")))
                .font(.subheadline)
                .foregroundStyle(Theme.textPrimary)
            if status == "pending" {
                if canDecide {
                    HStack(spacing: 10) {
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
                    .disabled(store.isDeciding)
                } else {
                    Text("An owner or an admin of the team applies it.")
                        .font(.footnote)
                        .foregroundStyle(Theme.textSecondary)
                }
            } else {
                let who = event.author.isEmpty ? "a person" : event.author
                Text(status == "applied" ? "Applied by \(who)" : "Dismissed by \(who)")
                    .font(.footnote)
                    .foregroundStyle(status == "applied" ? Theme.accent : Theme.textSecondary)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        .panel()
    }

    private func capitalized(_ s: String) -> String {
        guard let first = s.first else { return s }
        return String(first).uppercased() + String(s.dropFirst())
    }
}

/// The loading bubble of a running turn of the bot: the text that the agent
/// writes and a short line for each of its steps, as they come. The final
/// reply replaces it; the history does not keep it.
private struct WorkingBubble: View {
    let name: String
    let lines: [BotOutputLine]

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 5) {
                Circle().fill(Theme.accent).frame(width: 6, height: 6)
                Text(name).foregroundStyle(Theme.textPrimary)
                Text("working").foregroundStyle(Theme.textSecondary)
            }
            .font(.caption2.weight(.medium))
            .padding(.leading, 4)
            VStack(alignment: .leading, spacing: 6) {
                ForEach(lines) { line in
                    if line.isStep {
                        // `Label` alone is the label of a task.
                        SwiftUI.Label(line.text, systemImage: "wrench.and.screwdriver")
                            .font(.caption)
                            .foregroundStyle(Theme.textSecondary)
                            .lineLimit(1)
                    } else {
                        MarkdownText(content: line.text)
                            .foregroundStyle(Theme.textSecondary)
                    }
                }
                ProgressView()
                    .controlSize(.small)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
            .panel()
        }
        .padding(.trailing, 24)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(name) is working")
    }
}

private struct ChannelLine: View {
    let icon: String
    let text: String
    let time: String
    var danger = false

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Image(systemName: icon)
                .font(.caption2)
                .foregroundStyle(Theme.textSecondary)
            Text(text)
                .font(.caption)
                .foregroundStyle(danger ? Theme.danger : Theme.textSecondary)
            Spacer(minLength: 4)
            ChannelTime(time)
        }
    }
}

private struct ChannelTime: View {
    let value: String
    init(_ value: String) { self.value = value }
    var body: some View {
        Text(TimeFormatting.short(value))
            .font(.caption2)
            .foregroundStyle(Theme.textSecondary.opacity(0.8))
    }
}
