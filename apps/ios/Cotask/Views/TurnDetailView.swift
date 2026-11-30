import SwiftUI

/// The work of one agent turn: its thinking, tool calls and text. The room
/// shows a turn as one row; this is where its work is visible. It is read
/// again while the turn runs.
struct TurnDetailView: View {
    let store: RoomStore
    let jobId: String

    @Environment(\.dismiss) private var dismiss
    @State private var messages: [TaskMessage] = []
    @State private var loaded = false

    private var live: Bool { store.isLive(jobId: jobId) }

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                ScrollViewReader { proxy in
                    ScrollView {
                        LazyVStack(alignment: .leading, spacing: 10) {
                            if messages.isEmpty {
                                Text(!loaded || live ? "Waiting for the agent…" : "This turn has no recorded output.")
                                    .font(.footnote)
                                    .foregroundStyle(Theme.textSecondary)
                            }
                            ForEach(messages) { TurnItem(message: $0) }
                            Color.clear.frame(height: 1).id("end")
                        }
                        .padding(16)
                    }
                    .onChange(of: messages.count) { _, _ in
                        if live { proxy.scrollTo("end", anchor: .bottom) }
                    }
                }
            }
            .navigationTitle("Turn")
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(Theme.surface, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Done") { dismiss() }
                }
                if live {
                    ToolbarItem(placement: .primaryAction) {
                        Button("Stop turn", role: .destructive) {
                            _Concurrency.Task { await store.cancelTurn(jobId: jobId) }
                        }
                        .tint(Color(hex: "#E5675A"))
                    }
                }
            }
        }
        .presentationDetents([.large])
        .task { await poll() }
    }

    /// Reads the turn, and again every two seconds while it runs.
    private func poll() async {
        while !_Concurrency.Task.isCancelled {
            messages = await store.turnMessages(jobId: jobId)
            loaded = true
            guard live else { return }
            try? await _Concurrency.Task.sleep(for: .seconds(2))
        }
    }
}

/// One item of the output of a turn.
private struct TurnItem: View {
    let message: TaskMessage
    @State private var expanded = false

    var body: some View {
        switch message.type {
        case "text":
            MarkdownText(content: message.content)
        case "thinking":
            Text(message.content)
                .font(.footnote.italic())
                .foregroundStyle(Theme.textSecondary)
                .frame(maxWidth: .infinity, alignment: .leading)
        case "tool_use":
            disclosure(icon: "wrench.and.screwdriver", title: message.tool.isEmpty ? "Tool" : message.tool,
                       summary: summary(message.input?.text ?? ""),
                       detail: message.input?.text ?? "")
        case "tool_result":
            disclosure(icon: "arrow.turn.down.right", title: "Result",
                       summary: summary(message.output.isEmpty ? message.content : message.output),
                       detail: message.output.isEmpty ? message.content : message.output)
        case "error":
            Text(message.content)
                .font(.footnote)
                .foregroundStyle(Color(hex: "#E5675A"))
                .frame(maxWidth: .infinity, alignment: .leading)
        default:
            EmptyView()
        }
    }

    private func disclosure(icon: String, title: String, summary: String, detail: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                withAnimation { expanded.toggle() }
            } label: {
                HStack(spacing: 6) {
                    Image(systemName: icon)
                    Text(title).fontWeight(.medium).foregroundStyle(Theme.textPrimary)
                    Text(summary).lineLimit(1)
                    Spacer(minLength: 0)
                    Image(systemName: "chevron.right")
                        .rotationEffect(.degrees(expanded ? 90 : 0))
                }
                .font(.caption)
                .foregroundStyle(Theme.textSecondary)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if expanded, !detail.isEmpty {
                ScrollView(.horizontal) {
                    Text(detail)
                        .font(.caption2.monospaced())
                        .foregroundStyle(Theme.textPrimary)
                        .textSelection(.enabled)
                        .padding(10)
                }
                .frame(maxHeight: 320)
                .background(Theme.surface)
                .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
            }
        }
        .padding(10)
        .panel()
    }

    private func summary(_ text: String) -> String {
        let line = text.split(separator: "\n", maxSplits: 1).first.map(String.init) ?? ""
        return String(line.prefix(80))
    }
}
