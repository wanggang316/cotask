import SwiftUI

/// The decision that waits for the person, if there is one: a question of
/// the owner, a run that needs attention, a run that ended without moving
/// the task, or a gate.
struct RoomDecisionView: View {
    let store: RoomStore
    @State private var verdict = ""

    var body: some View {
        if let room = store.room, let task = store.task {
            content(room: room, task: task)
        }
    }

    @ViewBuilder
    private func content(room: Room, task: Task) -> some View {
        let line = store.line
        let ask = room.owner?.ask
        let pendingQuestions = room.pendingWorkerQuestions
        let ownerWorking = room.owner?.working ?? false
        if let attention = room.run?.attention {
            VStack(spacing: 8) {
                if let ask { ownerCard(ask, line: line) }
                workerQuestionCards(pendingQuestions, ownerWorking: ownerWorking)
                attentionCard(attention)
            }
        } else if ask != nil || !pendingQuestions.isEmpty {
            VStack(spacing: 8) {
                if let ask { ownerCard(ask, line: line) }
                workerQuestionCards(pendingQuestions, ownerWorking: ownerWorking)
            }
        } else if room.parked == "failed" || room.parked == "finished" {
            Card(
                title: room.parked == "failed" ? "The last run failed" : "The workflow finished",
                text: room.detail.isEmpty ? "The issue is still in \(task.state)." : room.detail
            ) {
                actionButton("Run again", primary: true) { await store.resolve(.retry) }
            }
        } else if let line, line.handler.isEmpty, room.run == nil,
                  room.status == .needsInput || line.category == .inProgress {
            // A state with no handler in a state table: a gate for a person.
            Card(
                title: "Waits for you in \(task.state)",
                text: "Nobody handles this state. The issue continues when you move it."
            ) {
                lineMoves(line)
            }
        } else if let line, room.status == .needsInput, room.run == nil {
            Card(title: "Needs your decision", text: room.detail) {
                lineMoves(line)
            }
        } else if line == nil, room.status == .needsInput, room.run == nil {
            // A gate: the usual decision is to let the issue continue to the
            // state that follows; any other state is in the state menu.
            Card(
                title: "Waits for you in \(task.state)",
                text: "No workflow starts in this state. The issue continues when you move it."
            ) {
                if let next = store.nextState {
                    actionButton("Move to \(next.name)", primary: true) { await store.move(to: next) }
                }
            }
        } else if room.run?.waitKind == "input", room.status == .needsInput, let next = store.nextState {
            // An agent waits for a reply. The person can answer, or decide that
            // the discussion is over and let the issue continue.
            HStack(spacing: 8) {
                Text("Reply below, or continue when the issue is ready.")
                    .font(.footnote)
                    .foregroundStyle(Theme.textSecondary)
                Spacer(minLength: 4)
                actionButton("Move to \(next.name)", primary: true) { await store.move(to: next) }
            }
            .padding(10)
            .panel()
        }
    }

    @ViewBuilder
    private func workerQuestionCards(_ questions: [RoomWorkerQuestion], ownerWorking: Bool) -> some View {
        ForEach(questions) { question in
            let roleName = store.role(question.role)?.name ?? (question.role.isEmpty ? "Worker" : question.role)
            WorkerQuestionCard(
                question: question,
                roleName: roleName,
                ownerWorking: ownerWorking,
                isResolving: store.isResolving
            ) { answer in
                await store.replyWorker(questionId: question.id, answer: answer)
            }
        }
    }

    private func ownerCard(_ ask: RoomAsk, line: ProjectState?) -> some View {
        Card(
            title: ask.status == "escalate" ? "The owner needs your decision" : "The owner asks you",
            text: ask.text
        ) {
            if !ask.questions.isEmpty {
                StructuredAskCard(
                    title: "Answer to continue",
                    questions: ask.questions,
                    enabled: !store.isResolving,
                    onSubmit: { answers in
                        _Concurrency.Task { await store.answerOwnerAsk(answers) }
                    }
                )
            } else if !ask.options.isEmpty {
                ChoiceCard(
                    title: "Choose an option",
                    options: ask.options,
                    recommended: ask.recommended,
                    chosen: nil,
                    enabled: !store.isResolving,
                    onChoose: { choice in
                        _Concurrency.Task { await store.postQuickReply(choice) }
                    }
                )
            } else {
                Text("Reply in the box below.")
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
            if let line { lineMoves(line) }
        }
    }

    private func attentionCard(_ attention: RoomAttention) -> some View {
        let needsVerdict = !attention.verdicts.isEmpty && attention.actions.contains("accept")
        return Card(title: "Needs your decision", text: attention.reason) {
            if needsVerdict {
                HStack(spacing: 8) {
                    Text("Verdict")
                        .font(.caption)
                        .foregroundStyle(Theme.textSecondary)
                    Picker("Verdict", selection: $verdict) {
                        Text("As delivered").tag("")
                        ForEach(attention.verdicts, id: \.self) { Text($0).tag($0) }
                    }
                    .pickerStyle(.menu)
                    .tint(Theme.textPrimary)
                }
            }
            FlowLayout(spacing: 8) {
                ForEach(Array(attention.actions.enumerated()), id: \.element) { index, name in
                    if let action = RoomResolveAction(rawValue: name) {
                        actionButton(
                            action.title,
                            primary: index == 0 && action != .cancel,
                            destructive: action == .cancel
                        ) {
                            await store.resolve(action, verdict: action == .accept ? verdict : "")
                        }
                    }
                }
            }
        }
    }

    /// The moves that the line of a state offers: to its next and its back state.
    @ViewBuilder
    private func lineMoves(_ line: ProjectState) -> some View {
        let next = store.states.state(line.nextStateId)
        let back = store.states.state(line.backStateId)
        if next != nil || back != nil {
            FlowLayout(spacing: 8) {
                if let next {
                    actionButton("Move to \(next.name)", primary: true) { await store.move(to: next) }
                }
                if let back {
                    actionButton("Send back to \(back.name)", primary: false) { await store.move(to: back) }
                }
            }
        }
    }

    private func actionButton(
        _ title: String,
        primary: Bool,
        destructive: Bool = false,
        action: @escaping () async -> Void
    ) -> some View {
        Button {
            _Concurrency.Task { await action() }
        } label: {
            Text(title)
                .font(.footnote.weight(.medium))
                .foregroundStyle(primary ? Color.white : (destructive ? Theme.danger : Theme.textPrimary))
                .padding(.horizontal, 12)
                .padding(.vertical, 7)
                .background(primary ? Theme.accent : Theme.panel)
                .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                .overlay(
                    RoundedRectangle(cornerRadius: 8, style: .continuous)
                        .strokeBorder(primary ? Color.clear : Theme.border)
                )
        }
        .buttonStyle(.plain)
        .disabled(store.isResolving)
    }
}

/// A card for a pending question raised by a workflow handler.
private struct WorkerQuestionCard: View {
    let question: RoomWorkerQuestion
    let roleName: String
    let ownerWorking: Bool
    let isResolving: Bool
    let onSubmit: (String) async -> Bool

    @State private var answer = ""

    private var trimmed: String {
        answer.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        Card(title: "\(roleName) asks you", text: question.question) {
            if ownerWorking {
                Text("The owner is reviewing this question, or you can answer directly.")
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
            HStack(alignment: .bottom, spacing: 8) {
                TextField("Answer this worker…", text: $answer, axis: .vertical)
                    .lineLimit(1...4)
                    .font(.footnote)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 7)
                    .background(Theme.panel)
                    .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .overlay(
                        RoundedRectangle(cornerRadius: 8, style: .continuous)
                            .strokeBorder(Theme.border)
                    )
                    .disabled(isResolving)
                Button {
                    let reply = trimmed
                    guard !reply.isEmpty else { return }
                    _Concurrency.Task {
                        if await onSubmit(reply) {
                            answer = ""
                        }
                    }
                } label: {
                    Text("Reply")
                        .font(.footnote.weight(.medium))
                        .foregroundStyle(Color.white)
                        .padding(.horizontal, 12)
                        .padding(.vertical, 7)
                        .background(Theme.accent)
                        .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                }
                .buttonStyle(.plain)
                .disabled(isResolving || trimmed.isEmpty)
            }
        }
    }
}

/// A card that asks the person for a decision.
private struct Card<Content: View>: View {
    let title: String
    let text: String
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title)
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(Theme.textPrimary)
                if !text.isEmpty {
                    Text(text)
                        .font(.footnote)
                        .foregroundStyle(Theme.textSecondary)
                        .lineLimit(6)
                }
            }
            content()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        .background(Theme.warmAccent.opacity(0.08))
        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: 12).strokeBorder(Theme.warmAccent.opacity(0.45)))
    }
}
