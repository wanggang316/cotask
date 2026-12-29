import SwiftUI

// MARK: - Writing schedules

struct ScheduleTriggerInput: Encodable {
    let cron: String
    let timezone: String
    let enabled: Bool
}

/// The fields of a schedule that a person sets. The project and the mode are
/// sent only when the schedule is created.
struct ScheduleInput: Encodable {
    var projectId: String?
    var mode: String?
    var name: String
    var instructions: String
    var initialStateId: String?
    var titleTemplate: String
    var agentId: String?
    var precheckCmd: String
    var runsIn: String
    var resultsTo: String
    var triggers: [ScheduleTriggerInput]

    enum CodingKeys: String, CodingKey {
        case projectId, mode, name, instructions, initialStateId, titleTemplate, agentId, precheckCmd, runsIn, resultsTo, triggers
    }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encodeIfPresent(projectId, forKey: .projectId)
        try c.encodeIfPresent(mode, forKey: .mode)
        try c.encode(name, forKey: .name)
        try c.encode(instructions, forKey: .instructions)
        // null means the first todo state of the project.
        if let initialStateId { try c.encode(initialStateId, forKey: .initialStateId) } else { try c.encodeNil(forKey: .initialStateId) }
        try c.encode(titleTemplate, forKey: .titleTemplate)
        if let agentId { try c.encode(agentId, forKey: .agentId) } else { try c.encodeNil(forKey: .agentId) }
        try c.encode(precheckCmd, forKey: .precheckCmd)
        try c.encode(runsIn, forKey: .runsIn)
        try c.encode(resultsTo, forKey: .resultsTo)
        try c.encode(triggers, forKey: .triggers)
    }
}

private struct CronPreview: Decodable {
    let times: [String]
}

extension APIClient {
    func createSchedule(_ input: ScheduleInput) async throws -> Schedule {
        try await send(.POST, "/schedules", body: input, as: Schedule.self)
    }

    func updateSchedule(id: String, _ input: ScheduleInput) async throws -> Schedule {
        try await send(.PATCH, "/schedules/\(id)", body: input, as: Schedule.self)
    }

    /// Archives the schedule: it stops running, and its tasks stay.
    func archiveSchedule(id: String) async throws {
        try await sendNoContent(.DELETE, "/schedules/\(id)")
    }

    /// The next run times of a cron expression; an error names what is wrong with it.
    func cronPreview(cron: String, timezone: String, count: Int = 3) async throws -> [String] {
        try await send(
            .GET, "/schedules/preview",
            query: [
                URLQueryItem(name: "cron", value: cron),
                URLQueryItem(name: "timezone", value: timezone),
                URLQueryItem(name: "count", value: String(count)),
            ],
            as: CronPreview.self
        ).times
    }
}

/// One trigger in the editor: a preset, or a cron expression of its own.
struct TriggerForm: Identifiable, Equatable {
    enum Frequency: String, CaseIterable, Identifiable {
        case daily, weekdays, weekly, hourly, custom
        var id: String { rawValue }
        var label: String {
            switch self {
            case .daily: return "Every day"
            case .weekdays: return "Weekdays (Mon–Fri)"
            case .weekly: return "Every week"
            case .hourly: return "Every hour"
            case .custom: return "Custom (cron)"
            }
        }
    }

    static let weekdays = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"]

    let id = UUID()
    var frequency: Frequency = .weekdays
    var hour = 9
    var minute = 0
    /// 0 (Sunday) to 6, for weekly.
    var weekday = 1
    /// The minute of an hourly trigger.
    var hourlyMinute = 0
    var cron = "0 9 * * 1-5"
    var timezone = TimeZone.current.identifier
    var enabled = true

    static func == (a: TriggerForm, b: TriggerForm) -> Bool {
        a.id == b.id && a.cronExpression == b.cronExpression && a.timezone == b.timezone && a.enabled == b.enabled
    }

    var cronExpression: String {
        switch frequency {
        case .daily: return "\(minute) \(hour) * * *"
        case .weekdays: return "\(minute) \(hour) * * 1-5"
        case .weekly: return "\(minute) \(hour) * * \(weekday)"
        case .hourly: return "\(hourlyMinute) * * * *"
        case .custom: return cron.trimmingCharacters(in: .whitespaces)
        }
    }

    /// The time of day, for the picker.
    var time: Date {
        get { Calendar.current.date(from: DateComponents(hour: hour, minute: minute)) ?? Date() }
        set {
            let c = Calendar.current.dateComponents([.hour, .minute], from: newValue)
            hour = c.hour ?? 9
            minute = c.minute ?? 0
        }
    }

    init() {}

    /// The editor form of a stored trigger: a preset when the expression has
    /// one of their shapes, the expression itself otherwise.
    init(cron: String, timezone: String, enabled: Bool) {
        self.cron = cron
        self.timezone = timezone
        self.enabled = enabled
        frequency = .custom
        let f = cron.split(separator: " ").map(String.init)
        guard f.count == 5, let m = Int(f[0]), m < 60, f[2] == "*", f[3] == "*" else { return }
        if f[1] == "*" && f[4] == "*" {
            frequency = .hourly
            hourlyMinute = m
            return
        }
        guard let h = Int(f[1]), h < 24 else { return }
        hour = h
        minute = m
        switch f[4] {
        case "*": frequency = .daily
        case "1-5": frequency = .weekdays
        default:
            if let d = Int(f[4]), (0...6).contains(d) {
                frequency = .weekly
                weekday = d
            }
        }
    }
}

/// Creates a schedule, or edits one: its name, project, what each run does,
/// its times, its instructions, and the state and title of its tasks.
struct ScheduleEditor: View {
    /// Nil creates a schedule.
    let schedule: Schedule?
    /// The project of a new schedule; nil picks the first project.
    var initialProjectId: String? = nil
    let onSaved: (Schedule) async -> Void

    @Environment(AppStore.self) private var app
    @Environment(\.dismiss) private var dismiss

    @State private var name = ""
    @State private var projectId = ""
    @State private var mode = "create_task"
    @State private var instructions = ""
    @State private var initialStateId = ""
    @State private var titleTemplate = ""
    @State private var agentId = ""
    @State private var agents: [Agent] = []
    @State private var precheckCmd = ""
    @State private var runsIn = "channel"
    @State private var resultsTo = "channel"
    @State private var triggers: [TriggerForm] = [TriggerForm()]
    @State private var busy = false
    @State private var errorMessage: String?
    @State private var started = false

    private let api = APIClient.shared

    private var projects: [Project] {
        app.data.projects.filter { !$0.isArchived || $0.id == projectId }
    }

    private var currentUserId: String? {
        if case .authenticated(let user) = app.phase { return user.id }
        return nil
    }

    private var ownedAgents: [Agent] {
        agents.filter { !$0.isArchived && $0.ownerId == currentUserId }
    }

    private var isShellPrecheck: Bool {
        let trimmed = precheckCmd.trimmingCharacters(in: .whitespaces)
        return !trimmed.isEmpty && !trimmed.hasPrefix("builtin:")
    }

    private var valid: Bool {
        !name.trimmingCharacters(in: .whitespaces).isEmpty && !projectId.isEmpty && !triggers.isEmpty
            && triggers.allSatisfy { !$0.cronExpression.isEmpty }
            && (!isShellPrecheck || !agentId.isEmpty)
    }

    var body: some View {
        FormSheet(
            title: schedule == nil ? "New schedule" : "Edit schedule",
            submitIcon: schedule == nil ? "arrow.up" : "checkmark",
            submitLabel: schedule == nil ? "Create" : "Save",
            canSubmit: valid && !busy,
            submitting: busy,
            onClose: { dismiss() },
            onSubmit: save
        ) {
            if let errorMessage {
                GroupSection {
                    Text(errorMessage).font(.callout).foregroundStyle(.red)
                }
            }
            GroupSection {
                TextField("Name, e.g. Weekly report", text: $name)
                Picker("Project", selection: $projectId) {
                    if projectId.isEmpty { Text("Choose a project").tag("") }
                    ForEach(projects) { p in
                        Text("\(p.name) (\(p.key))").tag(p.id)
                    }
                }
                .disabled(schedule != nil)
                Picker("Each run", selection: $mode) {
                    Text("Creates a task").tag("create_task")
                    Text("Wakes the bot").tag("run_only")
                }
                .disabled(schedule != nil)
            } footer: {
                if mode == "run_only" {
                    Text("The bot gets the instructions in the channel of the project. A project without a bot fails the run.")
                }
            }

            ForEach($triggers) { $trigger in
                TriggerSection(
                    trigger: $trigger,
                    number: (triggers.firstIndex { $0.id == trigger.id } ?? 0) + 1,
                    canRemove: triggers.count > 1
                ) {
                    triggers.removeAll { $0.id == trigger.id }
                }
            }
            if triggers.count < 10 {
                GroupSection {
                    Button {
                        var t = TriggerForm()
                        t.timezone = triggers.first?.timezone ?? TimeZone.current.identifier
                        triggers.append(t)
                    } label: {
                        SwiftUI.Label("Add a time", systemImage: "plus")
                    }
                }
            }

            GroupSection {
                TextEditor(text: $instructions)
                    .frame(minHeight: 140)
                    .font(.callout)
            } header: {
                Text("Instructions in Markdown")
            } footer: {
                Text(mode == "run_only"
                     ? "What the bot does at each run, e.g. triage the new tasks."
                     : "What the agents do at each run. It becomes the description of the task.")
            }

            GroupSection {
                TextField("builtin:has_open_tasks or shell command", text: $precheckCmd)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                if isShellPrecheck {
                    Picker("Precheck agent", selection: $agentId) {
                        Text("Choose an owned agent").tag("")
                        ForEach(ownedAgents) { ag in
                            Text(ag.name).tag(ag.id)
                        }
                        if !agentId.isEmpty && !ownedAgents.contains(where: { $0.id == agentId }) {
                            Text(agentId).tag(agentId)
                        }
                    }
                }
                if mode == "run_only" {
                    Picker("Runs in", selection: $runsIn) {
                        Text("Channel").tag("channel")
                        Text("New turn").tag("new")
                    }
                    Picker("Results to", selection: $resultsTo) {
                        Text("Channel").tag("channel")
                        Text("Quiet").tag("quiet")
                    }
                }
            } header: {
                Text("Precheck & delivery")
            } footer: {
                Text(isShellPrecheck
                     ? "Shell prechecks require an explicit runtime agent you own. Manual runs bypass prechecks."
                     : "Optional precheck skips scheduled runs when false. Manual runs bypass prechecks.")
            }

            if mode == "create_task" {
                GroupSection {
                    Picker("State", selection: $initialStateId) {
                        Text("The first todo state").tag("")
                        ForEach(app.data.states(for: projectId)) { state in
                            Text(state.name).tag(state.id)
                        }
                    }
                    TextField("{{name}} · {{date}}", text: $titleTemplate)
                        .textInputAutocapitalization(.never)
                } header: {
                    Text("The task of each run")
                } footer: {
                    Text("The state table decides who works on the task. The title can use {{name}}, {{date}} and {{time}}.")
                }
            }
        }
        .onAppear(perform: start)
        .task {
            agents = (try? await api.agents()) ?? []
        }
        .onChange(of: projectId) { old, new in
            if !old.isEmpty && old != new { initialStateId = "" }
            _Concurrency.Task { await app.data.loadStates(projectId: new.isEmpty ? nil : new) }
        }
    }

    private func start() {
        guard !started else { return }
        started = true
        if let schedule {
            name = schedule.name
            projectId = schedule.projectId
            mode = schedule.mode.isEmpty ? "create_task" : schedule.mode
            instructions = schedule.instructions
            initialStateId = schedule.initialStateId ?? ""
            titleTemplate = schedule.titleTemplate
            agentId = schedule.agentId ?? ""
            precheckCmd = schedule.precheckCmd
            runsIn = schedule.runsIn
            resultsTo = schedule.resultsTo
            triggers = schedule.triggers.map { TriggerForm(cron: $0.cron, timezone: $0.timezone, enabled: $0.enabled) }
            if triggers.isEmpty { triggers = [TriggerForm()] }
        } else {
            projectId = initialProjectId ?? app.data.projects.first { !$0.isArchived }?.id ?? ""
        }
    }

    private func save() {
        let input = ScheduleInput(
            projectId: schedule == nil ? projectId : nil,
            mode: schedule == nil ? mode : nil,
            name: name.trimmingCharacters(in: .whitespaces),
            instructions: instructions,
            initialStateId: initialStateId.isEmpty ? nil : initialStateId,
            titleTemplate: titleTemplate.trimmingCharacters(in: .whitespaces),
            agentId: isShellPrecheck ? (agentId.isEmpty ? nil : agentId) : nil,
            precheckCmd: precheckCmd.trimmingCharacters(in: .whitespaces),
            runsIn: runsIn,
            resultsTo: resultsTo,
            triggers: triggers.map {
                ScheduleTriggerInput(
                    cron: $0.cronExpression,
                    timezone: $0.timezone.trimmingCharacters(in: .whitespaces),
                    enabled: $0.enabled
                )
            }
        )
        busy = true
        errorMessage = nil
        _Concurrency.Task {
            defer { busy = false }
            do {
                let saved: Schedule
                if let schedule {
                    saved = try await api.updateSchedule(id: schedule.id, input)
                } else {
                    saved = try await api.createSchedule(input)
                }
                await onSaved(saved)
                dismiss()
            } catch APIError.unauthorized {
                await app.handleUnauthorized()
            } catch {
                errorMessage = message(error)
            }
        }
    }
}

/// One time of a schedule, with its next runs.
private struct TriggerSection: View {
    @Binding var trigger: TriggerForm
    let number: Int
    let canRemove: Bool
    let onRemove: () -> Void

    @State private var preview: [String] = []
    @State private var previewError: String?

    var body: some View {
        GroupSection {
            Picker("Repeat", selection: $trigger.frequency) {
                ForEach(TriggerForm.Frequency.allCases) { f in
                    Text(f.label).tag(f)
                }
            }
            switch trigger.frequency {
            case .daily, .weekdays, .weekly:
                if trigger.frequency == .weekly {
                    Picker("On", selection: $trigger.weekday) {
                        ForEach(0..<7, id: \.self) { d in
                            Text(TriggerForm.weekdays[d]).tag(d)
                        }
                    }
                }
                DatePicker("At", selection: $trigger.time, displayedComponents: .hourAndMinute)
            case .hourly:
                Stepper("At minute \(trigger.hourlyMinute)", value: $trigger.hourlyMinute, in: 0...59)
            case .custom:
                TextField("0 9 * * 1-5", text: $trigger.cron)
                    .font(.callout.monospaced())
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
            HStack {
                Text("Time zone")
                Spacer()
                TextField("Asia/Shanghai", text: $trigger.timezone)
                    .multilineTextAlignment(.trailing)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
            Toggle("On", isOn: $trigger.enabled)
            if canRemove {
                Button("Remove this time", role: .destructive, action: onRemove)
            }
        } header: {
            Text(number == 1 ? "When" : "Time \(number)")
        } footer: {
            if let previewError {
                Text(previewError).foregroundStyle(.red)
            } else if !preview.isEmpty {
                Text("Next: " + preview.map { ScheduleText.time($0, zone: trigger.timezone) }.joined(separator: " · "))
            }
        }
        .task(id: "\(trigger.cronExpression)|\(trigger.timezone)") {
            // Waits for the typing to stop before asking the server.
            try? await _Concurrency.Task.sleep(for: .milliseconds(400))
            if _Concurrency.Task.isCancelled { return }
            let cron = trigger.cronExpression
            let zone = trigger.timezone.trimmingCharacters(in: .whitespaces)
            guard !cron.isEmpty, !zone.isEmpty else { return }
            do {
                preview = try await APIClient.shared.cronPreview(cron: cron, timezone: zone)
                previewError = nil
            } catch {
                if _Concurrency.Task.isCancelled { return }
                preview = []
                previewError = message(error)
            }
        }
    }
}
