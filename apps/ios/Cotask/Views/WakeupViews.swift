import SwiftUI

// MARK: - Wakeups of a task

/// A time at which the owner of a task comes back to it with an
/// instruction. It fires once, or on a cron until a day.
struct Wakeup: Decodable, Hashable, Identifiable {
    let id: String
    let instruction: String
    /// Empty for a wakeup that fires once.
    let cron: String
    let timezone: String
    let until: String?
    let nextRunAt: String?
    /// Who set it: user, owner, agent or bot.
    let createdRole: String

    enum CodingKeys: String, CodingKey { case id, instruction, cron, timezone, until, nextRunAt, createdRole }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String { ((try? c.decodeIfPresent(String.self, forKey: key)) ?? nil) ?? "" }
        id = try c.decode(String.self, forKey: .id)
        instruction = text(.instruction)
        cron = text(.cron)
        timezone = text(.timezone).isEmpty ? TimeZone.current.identifier : text(.timezone)
        until = (try? c.decodeIfPresent(String.self, forKey: .until)) ?? nil
        nextRunAt = (try? c.decodeIfPresent(String.self, forKey: .nextRunAt)) ?? nil
        createdRole = text(.createdRole)
    }

    var setBy: String? {
        switch createdRole {
        case "owner": return "the owner"
        case "agent": return "an agent"
        case "bot": return "the bot"
        default: return nil
        }
    }

    var detail: String {
        var parts: [String] = []
        if !cron.isEmpty {
            parts.append("\(ScheduleText.describe(cron: cron)) until \(ScheduleText.time(until, zone: timezone))")
        }
        if !instruction.isEmpty { parts.append(instruction) }
        return parts.isEmpty ? "No instruction" : parts.joined(separator: " · ")
    }
}

struct WakeupInput: Encodable {
    var instruction: String
    var at: String?
    var cron: String?
    var timezone: String
    var until: String?
}

/// An active event-driven wait or bounded watch-pr loop on a task/project.
struct EventWait: Decodable, Hashable, Identifiable {
    let id: String
    let projectId: String
    let taskId: String?
    let kind: String
    let eventPattern: String
    let instruction: String
    let deadlineAt: String?
    let status: String
    let maxAttempts: Int
    let attemptCount: Int

    enum CodingKeys: String, CodingKey {
        case id, projectId, taskId, kind, eventPattern, instruction, deadlineAt, status, maxAttempts, attemptCount
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String { ((try? c.decodeIfPresent(String.self, forKey: key)) ?? nil) ?? "" }
        id = try c.decode(String.self, forKey: .id)
        projectId = text(.projectId)
        taskId = (try? c.decodeIfPresent(String.self, forKey: .taskId)) ?? nil
        kind = text(.kind).isEmpty ? "event" : text(.kind)
        eventPattern = text(.eventPattern)
        instruction = text(.instruction)
        deadlineAt = (try? c.decodeIfPresent(String.self, forKey: .deadlineAt)) ?? nil
        status = text(.status).isEmpty ? "active" : text(.status)
        maxAttempts = (try? c.decodeIfPresent(Int.self, forKey: .maxAttempts)) ?? 1
        attemptCount = (try? c.decodeIfPresent(Int.self, forKey: .attemptCount)) ?? 0
    }
}

extension APIClient {
    /// The active wakeups of a task.
    func wakeups(taskId: String) async throws -> [Wakeup] {
        try await send(.GET, "/tasks/\(taskId)/wakeups", as: [Wakeup].self)
    }

    func createWakeup(taskId: String, _ input: WakeupInput) async throws -> Wakeup {
        try await send(.POST, "/tasks/\(taskId)/wakeups", body: input, as: Wakeup.self)
    }

    func cancelWakeup(taskId: String, id: String) async throws {
        _ = try await send(.DELETE, "/tasks/\(taskId)/wakeups/\(id)", as: Wakeup.self)
    }

    func taskWaits(taskId: String) async throws -> [EventWait] {
        try await send(.GET, "/tasks/\(taskId)/waits", as: [EventWait].self)
    }

    func cancelTaskWait(taskId: String, id: String) async throws {
        try await sendNoContent(.DELETE, "/tasks/\(taskId)/waits/\(id)")
    }

    func watchPR(taskId: String, prNumber: Int? = nil, maxAttempts: Int = 2) async throws -> EventWait {
        struct Body: Encodable {
            let prNumber: Int?
            let maxAttempts: Int
        }
        return try await send(.POST, "/tasks/\(taskId)/watch-pr", body: Body(prNumber: prNumber, maxAttempts: maxAttempts), as: EventWait.self)
    }
}

/// The wakeups of a task in its room. A person sets one here; the owner
/// sets its own from a turn. They end with the task.
struct RoomWakeups: View {
    let taskId: String
    /// Changes when the room changes, to read the wakeups again.
    let refresh: Int

    @State private var wakeups: [Wakeup] = []
    @State private var waits: [EventWait] = []
    @State private var adding = false
    @State private var errorMessage: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                if !wakeups.isEmpty || !waits.isEmpty { SectionTitle("Wakeups & waits") }
                Button {
                    adding = true
                } label: {
                    SwiftUI.Label("Set a wakeup", systemImage: "alarm")
                        .font(.footnote)
                        .foregroundStyle(Theme.textSecondary)
                }
            }
            if !wakeups.isEmpty || !waits.isEmpty {
                VStack(spacing: 0) {
                    ForEach(wakeups) { w in
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            Image(systemName: "alarm")
                                .font(.caption)
                                .foregroundStyle(Theme.textSecondary)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(ScheduleText.time(w.nextRunAt, zone: w.timezone))
                                    .font(.footnote)
                                    .foregroundStyle(Theme.textPrimary)
                                Text(w.detail + (w.setBy.map { " · by \($0)" } ?? ""))
                                    .font(.caption)
                                    .foregroundStyle(Theme.textSecondary)
                                    .lineLimit(2)
                            }
                            Spacer(minLength: 4)
                            Button {
                                cancel(w)
                            } label: {
                                Image(systemName: "xmark")
                                    .font(.caption)
                                    .foregroundStyle(Theme.textSecondary)
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel("Cancel the wakeup")
                        }
                        .padding(.horizontal, ActivityStyle.padding)
                        .padding(.vertical, 10)
                        if w.id != wakeups.last?.id || !waits.isEmpty {
                            Divider().overlay(Theme.border)
                        }
                    }
                    ForEach(waits) { ew in
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            Image(systemName: ew.kind == "watch_pr" ? "eye" : "dot.radiowaves.left.and.right")
                                .font(.caption)
                                .foregroundStyle(Theme.accent)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(ew.kind == "watch_pr" ? "watch-pr (\(ew.attemptCount)/\(ew.maxAttempts))" : ew.eventPattern)
                                    .font(.footnote.monospaced())
                                    .foregroundStyle(Theme.textPrimary)
                                Text(ew.instruction.isEmpty ? ew.eventPattern : ew.instruction)
                                    .font(.caption)
                                    .foregroundStyle(Theme.textSecondary)
                                    .lineLimit(2)
                            }
                            Spacer(minLength: 4)
                            Button {
                                cancelWait(ew)
                            } label: {
                                Image(systemName: "xmark")
                                    .font(.caption)
                                    .foregroundStyle(Theme.textSecondary)
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel("Cancel event wait")
                        }
                        .padding(.horizontal, ActivityStyle.padding)
                        .padding(.vertical, 10)
                        if ew.id != waits.last?.id {
                            Divider().overlay(Theme.border)
                        }
                    }
                }
                .softCard()
            }
            if let errorMessage {
                Text(errorMessage)
                    .font(.caption)
                    .foregroundStyle(Theme.danger)
            }
        }
        .task(id: refresh) { await load() }
        .sheet(isPresented: $adding) {
            WakeupSheet { input in
                do {
                    _ = try await APIClient.shared.createWakeup(taskId: taskId, input)
                    await load()
                    return nil
                } catch {
                    return message(error)
                }
            }
        }
    }

    private func load() async {
        if let list = try? await APIClient.shared.wakeups(taskId: taskId) {
            wakeups = list
        }
        if let waitList = try? await APIClient.shared.taskWaits(taskId: taskId) {
            waits = waitList
        }
    }

    private func cancelWait(_ ew: EventWait) {
        _Concurrency.Task {
            do {
                try await APIClient.shared.cancelTaskWait(taskId: taskId, id: ew.id)
                errorMessage = nil
                await load()
            } catch {
                errorMessage = message(error)
            }
        }
    }

    private func cancel(_ w: Wakeup) {
        _Concurrency.Task {
            do {
                try await APIClient.shared.cancelWakeup(taskId: taskId, id: w.id)
                errorMessage = nil
                await load()
            } catch {
                errorMessage = message(error)
            }
        }
    }
}

/// Sets a wakeup: in a while, at a time, or repeated until a day.
private struct WakeupSheet: View {
    /// Returns the error, or nil when the wakeup was set.
    let onSet: (WakeupInput) async -> String?

    private enum When: String, CaseIterable, Identifiable {
        case tenMinutes, hour, tomorrow, at, repeating
        var id: String { rawValue }
        var label: String {
            switch self {
            case .tenMinutes: return "In 10 minutes"
            case .hour: return "In 1 hour"
            case .tomorrow: return "Tomorrow at 09:00"
            case .at: return "At a time"
            case .repeating: return "Repeat until a day"
            }
        }
    }

    private enum Repeat: String, CaseIterable, Identifiable {
        case daily, weekdays, hourly
        var id: String { rawValue }
        var label: String {
            switch self {
            case .daily: return "Every day"
            case .weekdays: return "Weekdays (Mon–Fri)"
            case .hourly: return "Every hour"
            }
        }
    }

    @Environment(\.dismiss) private var dismiss
    @State private var when = When.hour
    @State private var at = Date().addingTimeInterval(2 * 3600)
    @State private var repeatKind = Repeat.weekdays
    @State private var time = Calendar.current.date(from: DateComponents(hour: 9, minute: 0)) ?? Date()
    @State private var until = Date().addingTimeInterval(7 * 86_400)
    @State private var instruction = ""
    @State private var busy = false
    @State private var errorMessage: String?

    private let zone = TimeZone.current.identifier

    @FocusState private var focused: Bool

    var body: some View {
        ComposerSheet(
            submitIcon: "checkmark",
            submitLabel: "Set wakeup",
            canSubmit: !busy,
            submitting: busy,
            onClose: { dismiss() },
            onSubmit: set
        ) {
            ComposerCapsule(text: "Wakeup") {
                Image(systemName: "alarm").foregroundStyle(Theme.accent)
            }
        } content: {
            ComposerBodyField(prompt: "What should the owner check or do then?", text: $instruction, minLines: 3)
                .focused($focused)
            if when == .at || when == .repeating {
                ComposerCard {
                    if when == .at {
                        ComposerRow(title: "At", systemImage: "calendar", divider: false) {
                            DatePicker("", selection: $at, in: Date()..., displayedComponents: [.date, .hourAndMinute])
                                .labelsHidden()
                        }
                    } else {
                        ComposerRow(title: repeatKind == .hourly ? "At minute of" : "At", systemImage: "clock") {
                            DatePicker("", selection: $time, displayedComponents: .hourAndMinute)
                                .labelsHidden()
                        }
                        ComposerRow(title: "Until", systemImage: "calendar", divider: false) {
                            DatePicker("", selection: $until, in: Date()..., displayedComponents: .date)
                                .labelsHidden()
                        }
                    }
                }
                .tint(Theme.accent)
            }
            ComposerNote(text: "Times are in \(zone).", icon: "globe")
            if let errorMessage {
                ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                    .padding(.horizontal, -16)
            }
        } bar: {
            PillBar {
                Menu {
                    ForEach(When.allCases) { w in
                        Button { when = w } label: {
                            if w == when { SwiftUI.Label(w.label, systemImage: "checkmark") } else { Text(w.label) }
                        }
                    }
                } label: {
                    PropertyPill(when.label, systemImage: "alarm")
                }
                if when == .repeating {
                    Menu {
                        ForEach(Repeat.allCases) { r in
                            Button { repeatKind = r } label: {
                                if r == repeatKind { SwiftUI.Label(r.label, systemImage: "checkmark") } else { Text(r.label) }
                            }
                        }
                    } label: {
                        PropertyPill(repeatKind.label, systemImage: "repeat")
                    }
                }
            }
        }
        .presentationDetents([.medium, .large])
    }

    private func iso(_ date: Date) -> String {
        ISO8601DateFormatter().string(from: date)
    }

    private func input() -> WakeupInput? {
        let now = Date()
        let text = instruction.trimmingCharacters(in: .whitespacesAndNewlines)
        var input = WakeupInput(instruction: text, timezone: zone)
        switch when {
        case .tenMinutes:
            input.at = iso(now.addingTimeInterval(600))
        case .hour:
            input.at = iso(now.addingTimeInterval(3600))
        case .tomorrow:
            let tomorrow = Calendar.current.date(byAdding: .day, value: 1, to: now) ?? now
            input.at = iso(Calendar.current.date(bySettingHour: 9, minute: 0, second: 0, of: tomorrow) ?? tomorrow)
        case .at:
            guard at > now else {
                errorMessage = "Pick a time in the future."
                return nil
            }
            input.at = iso(at)
        case .repeating:
            let c = Calendar.current.dateComponents([.hour, .minute], from: time)
            let h = c.hour ?? 9, m = c.minute ?? 0
            switch repeatKind {
            case .daily: input.cron = "\(m) \(h) * * *"
            case .weekdays: input.cron = "\(m) \(h) * * 1-5"
            case .hourly: input.cron = "\(m) * * * *"
            }
            let end = Calendar.current.date(bySettingHour: 23, minute: 59, second: 59, of: until) ?? until
            input.until = iso(end)
        }
        return input
    }

    private func set() {
        guard let input = input() else { return }
        busy = true
        _Concurrency.Task {
            errorMessage = await onSet(input)
            busy = false
            if errorMessage == nil { dismiss() }
        }
    }
}
