import SwiftUI

/// The page of a project: its issues and its schedules in two tabs, and a
/// settings button that opens the settings of the project in a sheet. It is
/// opened from the header of the channel of the project.
struct ProjectDetailView: View {
    @Environment(AppStore.self) private var app
    @Environment(\.dismiss) private var dismiss
    let projectId: String
    /// The project as the caller knew it, until the store has it.
    private let initial: Project

    enum Tab: Hashable { case issues, schedules }

    @State private var tab: Tab = .issues
    @State private var tasks: [Task] = []
    @State private var tasksLoaded = false
    @State private var schedules: [Schedule] = []
    @State private var schedulesLoaded = false
    @State private var errorMessage: String?
    @State private var showSettings = false
    @State private var creatingTask = false
    @State private var createIn: NewIssueTarget?
    private let folded = FoldedIssueGroups()
    @State private var creatingSchedule = false

    init(project: Project) {
        projectId = project.id
        initial = project
    }

    private var data: TaskStore { app.data }
    private var project: Project { data.project(for: projectId) ?? initial }

    var body: some View {
        VStack(spacing: 0) {
            Picker("View", selection: $tab) {
                Text("Issues").tag(Tab.issues)
                Text("Schedules").tag(Tab.schedules)
            }
            .pickerStyle(.segmented)
            .padding(.horizontal, 16)
            .padding(.top, 4)
            .padding(.bottom, 8)

            if let errorMessage {
                ErrorBanner(message: errorMessage) { self.errorMessage = nil }
                    .padding(.bottom, 8)
            }

            switch tab {
            case .issues: issues
            case .schedules: scheduleList
            }
        }
        .background(background.ignoresSafeArea())
        .toolbar {
            ToolbarItem(placement: .principal) {
                HStack(spacing: 6) {
                    ProjectDot(color: project.color, icon: project.icon, size: 10)
                    Text(project.name)
                        .font(.headline)
                        .foregroundStyle(Theme.textPrimary)
                        .lineLimit(1)
                }
                .accessibilityElement(children: .combine)
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button {
                    if tab == .issues { creatingTask = true } else { creatingSchedule = true }
                } label: {
                    Image(systemName: "plus")
                }
                .disabled(project.isArchived)
                .accessibilityLabel(tab == .issues ? "New issue" : "New schedule")
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button {
                    showSettings = true
                } label: {
                    Image(systemName: "gearshape")
                }
                .accessibilityLabel("Project settings")
            }
        }
        .navigationTitle(project.name)
        .navigationBarTitleDisplayMode(.inline)
        .sheet(isPresented: $showSettings) {
            ProjectSettingsView(project: project) {
                // The project was deleted: leave its page.
                dismiss()
            }
        }
        .sheet(isPresented: $creatingTask, onDismiss: { _Concurrency.Task { await loadTasks() } }) {
            CreateTaskView(projectId: projectId)
        }
        .sheet(item: $createIn, onDismiss: { _Concurrency.Task { await loadTasks() } }) { target in
            CreateTaskView(projectId: projectId, status: target.status, stateId: target.stateId)
        }
        .sheet(isPresented: $creatingSchedule) {
            ScheduleEditor(schedule: nil, initialProjectId: projectId) { _ in await loadSchedules() }
        }
        .task { await loadTasks() }
        .task { await data.loadStates(projectId: projectId) }
        .task(id: tab) {
            if tab == .schedules && !schedulesLoaded { await loadSchedules() }
        }
    }

    private var background: Color {
        tab == .issues ? Theme.background : Theme.groupedBackground
    }

    // MARK: - Issues

    @ViewBuilder
    private var issues: some View {
        if tasks.isEmpty && tasksLoaded {
            ScrollView {
                EmptyStateView(
                    icon: "tray",
                    title: "No issues",
                    message: "Create the first issue of \(project.name) with the + button."
                )
                .padding(.top, 60)
            }
            .refreshable { await loadTasks() }
        } else if !tasksLoaded {
            ProgressView().tint(Theme.textSecondary).frame(maxHeight: .infinity)
        } else {
            List {
                ForEach(issueGroups(tasks, states: data.states(for: projectId))) { group in
                    // The header is the first row of its section, not a section header:
                    // a List reloads a changed section header with a cross-fade, which
                    // flashed on every fold. A row updates in place, so the chevron
                    // turns and the rows below slide in and out as list rows do.
                    Section {
                        IssueGroupHeader(
                            group: group,
                            folded: folded.isFolded(group),
                            onToggle: { withAnimation(.easeInOut(duration: 0.25)) { folded.toggle(group) } },
                            onCreate: project.isArchived ? nil : {
                                createIn = NewIssueTarget(status: group.category, stateId: group.stateId)
                            }
                        )
                        .issueGroupHeaderRow()
                        if !folded.isFolded(group) {
                            ForEach(group.tasks) { task in row(task) }
                        }
                    }
                }
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            .background(Theme.background)
            .refreshable { await loadTasks() }
        }
    }

    private func row(_ task: Task) -> some View {
        ZStack {
            // A view link, not a value: this page itself can be pushed by a
            // view link (from the bot), and a pushed value would pop it.
            NavigationLink {
                issue(task.id)
            } label: { EmptyView() }.opacity(0)
            TaskRow(task: task, projectName: nil)
        }
        .listRowInsets(EdgeInsets(top: 6, leading: 16, bottom: 6, trailing: 16))
        .listRowBackground(Theme.background)
        .listRowSeparatorTint(Theme.border)
        .swipeActions(edge: .trailing, allowsFullSwipe: true) {
            Button(role: .destructive) {
                _Concurrency.Task {
                    if await data.deleteTask(task) { tasks.removeAll { $0.id == task.id } }
                }
            } label: {
                SwiftUI.Label("Delete", systemImage: "trash")
            }
        }
        .swipeActions(edge: .leading) {
            Button {
                _Concurrency.Task {
                    await data.toggleDone(task)
                    await loadTasks()
                }
            } label: {
                SwiftUI.Label(task.status == .done ? "Reopen" : "Done",
                              systemImage: task.status == .done ? "arrow.uturn.backward" : "checkmark")
            }
            .tint(Theme.status(.done))
        }
    }

    // MARK: - Schedules

    private var scheduleList: some View {
        List {
            if schedulesLoaded && schedules.isEmpty {
                EmptyStateView(
                    icon: "calendar.badge.clock",
                    title: "No schedules",
                    message: "A schedule can write the weekly report or triage the new issues of \(project.name) every morning."
                )
                .listRowBackground(Color.clear)
                .listRowSeparator(.hidden)
            } else if !schedulesLoaded {
                HStack { Spacer(); ProgressView().tint(Theme.textSecondary); Spacer() }
                    .listRowBackground(Color.clear)
                    .listRowSeparator(.hidden)
            }
            if !schedules.isEmpty {
                GroupSection {
                    ForEach(schedules) { schedule in
                        NavigationLink {
                            ScheduleDetailView(schedule: schedule) { await loadSchedules() }.hidesTabBar()
                        } label: {
                            ScheduleRow(schedule: schedule, projectKey: "")
                        }
                    }
                } footer: {
                    Text("Each run creates an issue in \(project.name), or wakes its bot.")
                }
            }
        }
        .groupedListStyle()
        .refreshable { await loadSchedules() }
    }

    // MARK: - Loading

    /// The detail of an issue of the project; a change shows in the list.
    private func issue(_ id: String) -> some View {
        RoomView(taskId: id) { changed in
            data.taskChanged(changed)
            if let i = tasks.firstIndex(where: { $0.id == changed.id }) { tasks[i] = changed }
        }
        .hidesTabBar()
    }

    private func loadTasks() async {
        var query = TaskQuery()
        query.projectId = projectId
        do {
            tasks = try await APIClient.shared.tasks(filter: query)
            tasksLoaded = true
        } catch APIError.unauthorized {
            await app.handleUnauthorized()
        } catch {
            if !(error is CancellationError) { errorMessage = message(error) }
        }
    }

    private func loadSchedules() async {
        do {
            schedules = try await APIClient.shared.schedules().filter { $0.projectId == projectId }
            schedulesLoaded = true
        } catch APIError.unauthorized {
            await app.handleUnauthorized()
        } catch {
            if !(error is CancellationError) { errorMessage = message(error) }
        }
    }
}

// MARK: - Settings

/// The settings of a project, in a sheet: its name, summary, icon and
/// colour, its workflow, and archive or delete.
struct ProjectSettingsView: View {
    @Environment(AppStore.self) private var app
    @Environment(\.dismiss) private var dismiss
    let project: Project
    /// Called after the project was deleted.
    var onDeleted: () -> Void = {}

    @State private var name = ""
    @State private var summary = ""
    @State private var color = ""
    @State private var icon = ""
    @State private var started = false
    @State private var saving = false
    @State private var confirmingDelete = false

    private var data: TaskStore { app.data }
    private var current: Project { data.project(for: project.id) ?? project }

    private var trimmedName: String { name.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var changed: Bool {
        trimmedName != current.name || summary != current.description || color != current.color || icon != current.icon
    }

    var body: some View {
        NavigationStack {
            List {
                Section {
                    header
                        .listRowBackground(Color.clear)
                        .listRowSeparator(.hidden)
                        .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 4, trailing: 16))
                }
                if let error = data.errorMessage {
                    ErrorBanner(message: error) { data.errorMessage = nil }
                        .listRowBackground(Color.clear)
                        .listRowInsets(EdgeInsets())
                }
                GroupSection {
                    TextField("Project name", text: $name)
                        .foregroundStyle(Theme.textPrimary)
                    TextField("Add a short summary…", text: $summary, axis: .vertical)
                        .lineLimit(1...5)
                        .foregroundStyle(Theme.textPrimary)
                } header: {
                    Text("Name and summary")
                }
                GroupSection {
                    NavigationLink {
                        ProjectLookView(color: $color, icon: $icon)
                    } label: {
                        HStack {
                            SettingsIconLabel(title: "Icon and color", icon: "paintpalette.fill", tint: Color(hex: "#FF9F0A"))
                            Spacer()
                            ProjectTile(color: color, icon: icon, size: 26)
                        }
                    }
                    HStack {
                        SettingsIconLabel(title: "Key", icon: "number", tint: Color(hex: "#8E8E93"))
                        Spacer()
                        Text(current.key)
                            .font(.body.monospaced())
                            .foregroundStyle(Theme.textSecondary)
                    }
                } footer: {
                    Text("Issues of this project are named \(current.key)-1, \(current.key)-2, and so on.")
                }
                GroupSection {
                    NavigationLink {
                        WorkflowView(projectId: project.id)
                    } label: {
                        SettingsIconLabel(title: "Workflow", icon: "point.3.connected.trianglepath.dotted", tint: Theme.accent)
                    }
                } footer: {
                    Text("States, the agents that handle them, the owner, the bot and the repository.")
                }
                GroupSection {
                    Button {
                        _Concurrency.Task {
                            let status = current.isArchived ? "active" : "archived"
                            _ = await data.updateProject(current, fields: ["status": AnyEncodable(status)])
                        }
                    } label: {
                        SettingsIconLabel(title: current.isArchived ? "Restore project" : "Archive project",
                                          icon: current.isArchived ? "tray.and.arrow.up.fill" : "archivebox.fill",
                                          tint: Color(hex: "#8E8E93"))
                    }
                    Button(role: .destructive) {
                        confirmingDelete = true
                    } label: {
                        SettingsIconLabel(title: "Delete project", icon: "trash.fill", tint: Theme.danger,
                                          titleColor: Theme.danger)
                    }
                }
            }
            .groupedListStyle()
            .disabled(saving)
            .navigationTitle("Project settings")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    if saving {
                        ProgressView()
                    } else {
                        Button("Save", action: save)
                            .fontWeight(.semibold)
                            .disabled(!changed || trimmedName.isEmpty)
                    }
                }
            }
            .confirmationDialog("Delete \(current.name)?", isPresented: $confirmingDelete, titleVisibility: .visible) {
                Button("Delete project", role: .destructive) {
                    _Concurrency.Task {
                        if await data.deleteProject(current) {
                            dismiss()
                            onDeleted()
                        }
                    }
                }
            } message: {
                Text("Its issues, schedules and channel are deleted too. This cannot be undone.")
            }
        }
        .tint(Theme.textPrimary)
        .onAppear(perform: start)
    }

    /// The project on top: its tile, its name and its key.
    private var header: some View {
        VStack(spacing: 6) {
            ProjectTile(color: color, icon: icon, size: 72)
                .padding(.bottom, 4)
            Text(trimmedName.isEmpty ? current.name : trimmedName)
                .font(.title2.weight(.bold))
                .foregroundStyle(Theme.textPrimary)
                .lineLimit(1)
            Text([current.key, current.isArchived ? "Archived" : nil].compactMap { $0 }.joined(separator: " · "))
                .font(.subheadline)
                .foregroundStyle(Theme.textSecondary)
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 8)
    }

    private func start() {
        guard !started else { return }
        started = true
        name = current.name
        summary = current.description
        color = current.color
        icon = current.icon
    }

    private func save() {
        saving = true
        let fields: [String: AnyEncodable] = [
            "name": AnyEncodable(trimmedName),
            "description": AnyEncodable(summary),
            "color": AnyEncodable(color),
            "icon": AnyEncodable(icon),
        ]
        _Concurrency.Task {
            let ok = await data.updateProject(current, fields: fields)
            saving = false
            if ok { dismiss() }
        }
    }
}

/// The icon and the colour of a project, on a page of the settings.
private struct ProjectLookView: View {
    @Binding var color: String
    @Binding var icon: String

    var body: some View {
        List {
            Section {
                ProjectTile(color: color, icon: icon, size: 72)
                    .frame(maxWidth: .infinity)
                    .listRowBackground(Color.clear)
                    .listRowSeparator(.hidden)
            }
            GroupSection {
                ColorSwatches(selection: $color, columns: 8, size: 26)
                    .padding(-8)
                    .frame(maxWidth: .infinity)
            } header: {
                Text("Color")
            }
            GroupSection {
                ProjectIconPicker(icon: $icon, color: color)
                    .frame(height: 300)
            } header: {
                Text("Icon")
            }
        }
        .groupedListStyle()
        .navigationTitle("Icon and color")
        .navigationBarTitleDisplayMode(.inline)
    }
}

/// The label of a row of a settings list: a white symbol on a coloured
/// rounded tile, and the title, as in the Settings app.
struct SettingsIconLabel: View {
    let title: String
    let icon: String
    let tint: Color
    var titleColor: Color = Theme.textPrimary

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: icon)
                .font(.system(size: 14, weight: .semibold))
                .foregroundStyle(.white)
                .frame(width: 29, height: 29)
                .background(tint, in: RoundedRectangle(cornerRadius: 7, style: .continuous))
                .accessibilityHidden(true)
            Text(title)
                .foregroundStyle(titleColor)
        }
    }
}
