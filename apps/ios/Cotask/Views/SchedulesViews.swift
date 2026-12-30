import SwiftUI

// MARK: - Schedules (ADR 0016)

/// A cron expression in an IANA time zone that says when a schedule runs.
struct ScheduleTrigger: Decodable, Hashable, Identifiable {
    let id: String
    let cron: String
    let timezone: String
    let enabled: Bool

    enum CodingKeys: String, CodingKey { case id, cron, timezone, enabled }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        cron = ((try? c.decodeIfPresent(String.self, forKey: .cron)) ?? nil) ?? ""
        timezone = ((try? c.decodeIfPresent(String.self, forKey: .timezone)) ?? nil) ?? "UTC"
        enabled = ((try? c.decodeIfPresent(Bool.self, forKey: .enabled)) ?? nil) ?? true
    }
}

/// One start of a schedule, from a trigger or by hand.
struct ScheduleRun: Decodable, Hashable, Identifiable {
    let id: String
    let source: String
    let plannedAt: String?
    /// pending | running | completed | canceled | skipped | failed
    let status: String
    let taskId: String?
    let taskIdentifier: String
    let reason: String
    let createdAt: String

    enum CodingKeys: String, CodingKey {
        case id, source, plannedAt, status, taskId, taskIdentifier, reason, createdAt
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String { ((try? c.decodeIfPresent(String.self, forKey: key)) ?? nil) ?? "" }
        id = try c.decode(String.self, forKey: .id)
        source = text(.source)
        plannedAt = (try? c.decodeIfPresent(String.self, forKey: .plannedAt)) ?? nil
        status = text(.status)
        taskId = (try? c.decodeIfPresent(String.self, forKey: .taskId)) ?? nil
        taskIdentifier = text(.taskIdentifier)
        reason = text(.reason)
        createdAt = text(.createdAt)
    }

    var statusLabel: String {
        switch status {
        case "pending": return "Starting"
        case "running": return "Running"
        case "completed": return "Completed"
        case "canceled": return "Canceled"
        case "skipped": return "Skipped"
        case "failed": return "Failed"
        default: return status
        }
    }

    var statusColor: Color {
        switch status {
        case "running": return Theme.accent
        case "completed": return Theme.success
        case "skipped": return Theme.warmAccent
        case "failed": return Theme.danger
        default: return Theme.textSecondary
        }
    }
}

/// Work of a project that starts at the times of its triggers: a run creates
/// a task, or wakes the bot of the project.
struct Schedule: Decodable, Hashable, Identifiable {
    let id: String
    let projectId: String
    let name: String
    let instructions: String
    /// create_task | run_only
    let mode: String
    /// active | paused | archived
    let status: String
    let pausedReason: String
    let initialStateId: String?
    let titleTemplate: String
    let agentId: String?
    let precheckCmd: String
    let precheckTimeoutSec: Int
    let runsIn: String
    let resultsTo: String
    let createdBy: String?
    let triggers: [ScheduleTrigger]
    let nextRunAt: String?
    let lastRun: ScheduleRun?

    enum CodingKeys: String, CodingKey {
        case id, projectId, name, instructions, mode, status, pausedReason, initialStateId, titleTemplate, agentId
        case precheckCmd, precheckTimeoutSec, runsIn, resultsTo
        case createdBy, triggers, nextRunAt, lastRun
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        func text(_ key: CodingKeys) -> String { ((try? c.decodeIfPresent(String.self, forKey: key)) ?? nil) ?? "" }
        id = try c.decode(String.self, forKey: .id)
        projectId = text(.projectId)
        name = text(.name)
        instructions = text(.instructions)
        mode = text(.mode)
        status = text(.status)
        pausedReason = text(.pausedReason)
        initialStateId = (try? c.decodeIfPresent(String.self, forKey: .initialStateId)) ?? nil
        titleTemplate = text(.titleTemplate)
        agentId = (try? c.decodeIfPresent(String.self, forKey: .agentId)) ?? nil
        precheckCmd = text(.precheckCmd)
        precheckTimeoutSec = (try? c.decodeIfPresent(Int.self, forKey: .precheckTimeoutSec)) ?? 30
        runsIn = text(.runsIn).isEmpty ? "channel" : text(.runsIn)
        resultsTo = text(.resultsTo).isEmpty ? "channel" : text(.resultsTo)
        createdBy = (try? c.decodeIfPresent(String.self, forKey: .createdBy)) ?? nil
        triggers = ((try? c.decodeIfPresent([ScheduleTrigger].self, forKey: .triggers)) ?? nil) ?? []
        nextRunAt = (try? c.decodeIfPresent(String.self, forKey: .nextRunAt)) ?? nil
        lastRun = (try? c.decodeIfPresent(ScheduleRun.self, forKey: .lastRun)) ?? nil
    }

    var isPaused: Bool { status == "paused" }
    var wakesBot: Bool { mode == "run_only" }

    /// The time zone of the first enabled trigger.
    var zone: String {
        (triggers.first { $0.enabled } ?? triggers.first)?.timezone ?? TimeZone.current.identifier
    }

    /// The enabled triggers in words, e.g. "Weekdays at 09:00".
    var whenText: String {
        let on = triggers.filter { $0.enabled }
        if on.isEmpty { return "No time is on" }
        return on.map { ScheduleText.describe(cron: $0.cron) }.joined(separator: ", ")
    }
}

private struct ScheduleStatusBody: Encodable {
    let status: String
}

extension APIClient {
    func schedules() async throws -> [Schedule] {
        try await send(.GET, "/schedules", as: [Schedule].self)
    }

    func setScheduleStatus(id: String, paused: Bool) async throws -> Schedule {
        try await send(.PATCH, "/schedules/\(id)", body: ScheduleStatusBody(status: paused ? "paused" : "active"), as: Schedule.self)
    }

    /// Runs the schedule now; a paused schedule runs too.
    func runSchedule(id: String) async throws -> ScheduleRun {
        try await send(.POST, "/schedules/\(id)/run", as: ScheduleRun.self)
    }

    func scheduleRuns(id: String, limit: Int = 10) async throws -> [ScheduleRun] {
        try await send(.GET, "/schedules/\(id)/runs", query: [URLQueryItem(name: "limit", value: String(limit))], as: [ScheduleRun].self)
    }
}

/// Cron expressions and times in words.
enum ScheduleText {
    private static let days = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"]

    /// The presets of the web editor in words; any other expression as it is.
    static func describe(cron: String) -> String {
        let f = cron.split(separator: " ").map(String.init)
        guard f.count == 5, let minute = Int(f[0]), f[2] == "*", f[3] == "*" else { return cron }
        let mm = String(format: "%02d", minute)
        if f[1] == "*" && f[4] == "*" { return "Every hour at :\(mm)" }
        guard let hour = Int(f[1]) else { return cron }
        let time = String(format: "%02d:%@", hour, mm)
        switch f[4] {
        case "*": return "Every day at \(time)"
        case "1-5": return "Weekdays at \(time)"
        default:
            if let d = Int(f[4]), d >= 0, d <= 6 { return "\(days[d])s at \(time)" }
            return cron
        }
    }

    /// A time in a time zone, e.g. "Mon, Dec 1, 09:00".
    static func time(_ iso: String?, zone: String) -> String {
        guard let iso, let date = DateFormatting.date(from: iso) else { return "—" }
        let f = DateFormatter()
        f.locale = Locale.current
        f.timeZone = TimeZone(identifier: zone) ?? .current
        f.setLocalizedDateFormatFromTemplate("EEE MMM d HH:mm")
        return f.string(from: date)
    }
}

/// The schedules of the projects of the team: create, edit, run now, pause,
/// resume and archive.
struct SchedulesView: View {
    @Environment(AppStore.self) private var app
    @State private var creating = false
    @State private var schedules: [Schedule] = []
    @State private var loaded = false
    @State private var errorMessage: String?

    var body: some View {
        ZStack {
            Theme.groupedBackground.ignoresSafeArea()
            List {
                if let errorMessage {
                    ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                }
                Section {
                    Text("Work that starts at set times. Each run creates a task in its project, or wakes the bot of the project.")
                        .font(.footnote)
                        .foregroundStyle(Theme.textSecondary)
                        .listRowSeparator(.hidden)
                        .listRowInsets(EdgeInsets(top: 4, leading: GroupedMetrics.inset + GroupedMetrics.padding, bottom: 4, trailing: GroupedMetrics.inset + GroupedMetrics.padding))
                }
                .listRowBackground(Color.clear)
                if loaded && schedules.isEmpty {
                    EmptyStateView(
                        icon: "calendar.badge.clock",
                        title: "No schedules",
                        message: "A schedule can write the weekly report or triage the new issues every morning."
                    )
                    .listRowBackground(Color.clear)
                    .listRowSeparator(.hidden)
                }
                if !schedules.isEmpty {
                    GroupSection {
                        ForEach(schedules) { schedule in
                            NavigationLink {
                                ScheduleDetailView(schedule: schedule) { await load() }.hidesTabBar()
                            } label: {
                                ScheduleRow(schedule: schedule, projectKey: projectKey(schedule.projectId))
                            }
                        }
                    }
                }
            }
            .groupedListStyle()
        }
        .navigationTitle("Schedules")
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    creating = true
                } label: {
                    Image(systemName: "plus")
                }
                .disabled(!app.data.projects.contains { !$0.isArchived })
                .accessibilityLabel("New schedule")
            }
        }
        .sheet(isPresented: $creating) {
            ScheduleEditor(schedule: nil) { _ in await load() }
        }
        .task { await load() }
        .refreshable { await load() }
    }

    private func projectKey(_ id: String) -> String {
        app.data.projects.first { $0.id == id }?.key ?? ""
    }

    private func load() async {
        do {
            schedules = try await APIClient.shared.schedules()
            loaded = true
        } catch APIError.unauthorized {
            await app.handleUnauthorized()
        } catch {
            errorMessage = message(error)
        }
    }
}

struct ScheduleRow: View {
    let schedule: Schedule
    let projectKey: String

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                Text(schedule.name)
                    .font(.body)
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1)
                if !projectKey.isEmpty {
                    Text(projectKey)
                        .font(.caption2.monospaced())
                        .foregroundStyle(Theme.textSecondary)
                }
                if schedule.wakesBot { Tag(text: "bot") }
                if schedule.isPaused { Tag(text: "paused") }
            }
            Text("\(schedule.whenText) · \(schedule.zone)")
                .font(.caption)
                .foregroundStyle(Theme.textSecondary)
                .lineLimit(1)
            HStack(spacing: 6) {
                Text(schedule.nextRunAt == nil ? "Not scheduled" : "Next \(ScheduleText.time(schedule.nextRunAt, zone: schedule.zone))")
                    .font(.caption2)
                    .foregroundStyle(Theme.textSecondary)
                if let run = schedule.lastRun {
                    RunBadge(run: run)
                }
            }
        }
        .padding(.vertical, 2)
    }
}

private struct Tag: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.caption2)
            .foregroundStyle(Theme.textSecondary)
            .padding(.horizontal, 6)
            .padding(.vertical, 1)
            .overlay(Capsule().strokeBorder(Theme.border))
    }
}

private struct RunBadge: View {
    let run: ScheduleRun

    var body: some View {
        HStack(spacing: 4) {
            Circle().fill(run.statusColor).frame(width: 6, height: 6)
            Text(run.statusLabel)
                .font(.caption2)
                .foregroundStyle(Theme.textSecondary)
        }
        .padding(.horizontal, 6)
        .padding(.vertical, 1)
        .overlay(Capsule().strokeBorder(Theme.border))
    }
}

/// One schedule: its times, its instructions, its last runs, and Run now,
/// Pause and Resume for its creator, an owner or an admin.
struct ScheduleDetailView: View {
    @Environment(AppStore.self) private var app
    @State var schedule: Schedule
    let onChange: () async -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var runs: [ScheduleRun] = []
    @State private var editing = false
    @State private var confirmingArchive = false
    @State private var busy = false
    @State private var notice: String?
    @State private var errorMessage: String?

    init(schedule: Schedule, onChange: @escaping () async -> Void) {
        _schedule = State(initialValue: schedule)
        self.onChange = onChange
    }

    private var canManage: Bool { app.canManage(createdBy: schedule.createdBy) }

    var body: some View {
        List {
            Group {
                if let errorMessage {
                    GroupSection {
                        Text(errorMessage).foregroundStyle(Theme.danger)
                    }
                }
                GroupSection("When") {
                    ForEach(schedule.triggers) { t in
                        VStack(alignment: .leading, spacing: 2) {
                            Text(ScheduleText.describe(cron: t.cron))
                                .foregroundStyle(t.enabled ? Theme.textPrimary : Theme.textSecondary)
                            Text("\(t.cron) · \(t.timezone)\(t.enabled ? "" : " · off")")
                                .font(.caption.monospaced())
                                .foregroundStyle(Theme.textSecondary)
                        }
                    }
                    LabeledContent("Next run") {
                        Text(schedule.nextRunAt == nil ? "Not scheduled" : ScheduleText.time(schedule.nextRunAt, zone: schedule.zone))
                    }
                    LabeledContent("Each run") {
                        Text(schedule.wakesBot ? "Wakes the bot" : "Creates a task")
                    }
                }
                if schedule.isPaused && !schedule.pausedReason.isEmpty {
                    GroupSection("Paused") {
                        Text(schedule.pausedReason)
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                    }
                }
                if !schedule.instructions.isEmpty {
                    GroupSection("Instructions") {
                        Text(schedule.instructions)
                            .font(.footnote)
                            .foregroundStyle(Theme.textPrimary)
                            .textSelection(.enabled)
                    }
                }
                if canManage {
                    GroupSection {
                        Button {
                            runNow()
                        } label: {
                            SwiftUI.Label("Run now", systemImage: "play.fill")
                        }
                        .disabled(busy)
                        Button {
                            setPaused(!schedule.isPaused)
                        } label: {
                            if schedule.isPaused {
                                SwiftUI.Label("Resume", systemImage: "arrow.clockwise")
                            } else {
                                SwiftUI.Label("Pause", systemImage: "pause.fill")
                            }
                        }
                        .disabled(busy)
                        Button(role: .destructive) {
                            confirmingArchive = true
                        } label: {
                            SwiftUI.Label("Archive", systemImage: "archivebox")
                        }
                        .disabled(busy)
                    } footer: {
                        if let notice {
                            Text(notice)
                        }
                    }
                } else {
                    GroupSection {
                        Text("Only its creator, an owner or an admin of the team changes this schedule.")
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                    }
                }
                GroupSection("Last runs") {
                    if runs.isEmpty {
                        Text("No runs yet.")
                            .font(.footnote)
                            .foregroundStyle(Theme.textSecondary)
                    }
                    ForEach(runs) { run in
                        HStack(spacing: 8) {
                            RunBadge(run: run)
                            VStack(alignment: .leading, spacing: 1) {
                                Text(ScheduleText.time(run.plannedAt ?? run.createdAt, zone: schedule.zone))
                                    .font(.caption)
                                    .foregroundStyle(Theme.textPrimary)
                                if !run.reason.isEmpty {
                                    Text(run.reason)
                                        .font(.caption2)
                                        .foregroundStyle(Theme.textSecondary)
                                        .lineLimit(2)
                                }
                            }
                            Spacer()
                            if !run.taskIdentifier.isEmpty {
                                Text(run.taskIdentifier)
                                    .font(.caption.monospaced())
                                    .foregroundStyle(Theme.textSecondary)
                            }
                        }
                    }
                }
            }
        }
        .groupedListStyle()
        .navigationTitle(schedule.name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if canManage {
                ToolbarItem(placement: .primaryAction) {
                    Button("Edit") { editing = true }
                }
            }
        }
        .sheet(isPresented: $editing) {
            ScheduleEditor(schedule: schedule) { updated in
                schedule = updated
                await onChange()
            }
        }
        .confirmationDialog("Archive this schedule?", isPresented: $confirmingArchive, titleVisibility: .visible) {
            Button("Archive", role: .destructive) { archive() }
        } message: {
            Text("It stops running. Its tasks stay.")
        }
        .task { await loadRuns() }
        .refreshable { await loadRuns() }
    }

    private func loadRuns() async {
        do {
            runs = try await APIClient.shared.scheduleRuns(id: schedule.id)
        } catch APIError.unauthorized {
            await app.handleUnauthorized()
        } catch {
            errorMessage = message(error)
        }
    }

    private func runNow() {
        busy = true
        notice = nil
        _Concurrency.Task {
            defer { busy = false }
            do {
                let run = try await APIClient.shared.runSchedule(id: schedule.id)
                if !run.taskIdentifier.isEmpty {
                    notice = "Created \(run.taskIdentifier)."
                } else if schedule.wakesBot && run.status == "completed" {
                    notice = "The bot of the project is woken."
                } else {
                    notice = "The run was \(run.status)\(run.reason.isEmpty ? "." : ": \(run.reason)")"
                }
                await loadRuns()
                await onChange()
            } catch APIError.unauthorized {
                await app.handleUnauthorized()
            } catch {
                errorMessage = message(error)
            }
        }
    }

    private func archive() {
        busy = true
        _Concurrency.Task {
            defer { busy = false }
            do {
                try await APIClient.shared.archiveSchedule(id: schedule.id)
                await onChange()
                dismiss()
            } catch APIError.unauthorized {
                await app.handleUnauthorized()
            } catch {
                errorMessage = message(error)
            }
        }
    }

    private func setPaused(_ paused: Bool) {
        busy = true
        _Concurrency.Task {
            defer { busy = false }
            do {
                schedule = try await APIClient.shared.setScheduleStatus(id: schedule.id, paused: paused)
                await onChange()
            } catch APIError.unauthorized {
                await app.handleUnauthorized()
            } catch {
                errorMessage = message(error)
            }
        }
    }
}
