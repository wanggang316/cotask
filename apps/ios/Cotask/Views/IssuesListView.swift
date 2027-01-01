import SwiftUI

/// The issues: the project in the title (all by default), the filters and
/// the sort in one row, and search behind a button.
struct IssuesListView: View {
    @Environment(AppStore.self) private var store
    @State private var showCreate = false
    @State private var createIn: NewIssueTarget?
    private let folded = FoldedIssueGroups()
    @State private var searchText = ""
    @State private var searching = false
    @FocusState private var searchFocused: Bool
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.displayScale) private var displayScale

    private var data: TaskStore { store.data }

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                content
            }
            .navigationTitle(navTitle)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { toolbarContent }
            .onChange(of: searchText) { _, newValue in
                data.query.search = newValue
                debounceRefresh()
            }
            .sheet(isPresented: $showCreate) {
                CreateTaskView()
            }
            .sheet(item: $createIn) { target in
                CreateTaskView(projectId: data.query.projectId,
                               status: target.status, stateId: target.stateId)
            }
            .task(id: data.query.projectId) {
                await data.loadStates(projectId: data.query.projectId)
            }
        }
    }

    @ViewBuilder
    private var content: some View {
        VStack(spacing: 0) {
            if searching { searchField }
            FilterBar()

            if let error = data.errorMessage {
                ErrorBanner(message: error) { data.errorMessage = nil }
                    .padding(.vertical, 8)
            }

            if data.tasks.isEmpty && !data.isLoading {
                ScrollView {
                    EmptyStateView(
                        icon: "tray",
                        title: "No issues",
                        message: emptyMessage
                    )
                    .padding(.top, 60)
                }
                .refreshable { await data.refreshTasks() }
            } else {
                taskList
            }
        }
    }

    /// The issues by status, as Linear lists them; the sort orders the
    /// issues inside a group. One project is grouped by its states.
    private var groups: [IssueGroup] {
        issueGroups(data.tasks, states: data.states(for: data.query.projectId))
    }

    private var taskList: some View {
        List {
            ForEach(groups) { group in
                Section {
                    if !folded.isFolded(group) {
                        ForEach(group.tasks) { task in row(task) }
                    }
                } header: {
                    IssueGroupHeader(
                        group: group,
                        folded: folded.isFolded(group),
                        onToggle: { withAnimation(.snappy) { folded.toggle(group) } },
                        onCreate: { createIn = NewIssueTarget(status: group.category, stateId: group.stateId) }
                    )
                    .listRowInsets(EdgeInsets(top: 0, leading: 16, bottom: 0, trailing: 8))
                }
            }
        }
        .issueGroupListStyle()
        .scrollContentBackground(.hidden)
        .background(Theme.background)
        .navigationDestination(for: String.self) { id in
            RoomView(taskId: id) { data.taskChanged($0) }.hidesTabBar()
        }
        .refreshable { await data.refreshTasks() }
    }

    private func row(_ task: Task) -> some View {
        ZStack {
            NavigationLink(value: task.id) { EmptyView() }.opacity(0)
            TaskRow(
                task: task,
                projectName: data.projectName(for: task.projectId),
                agentName: data.agent(for: task.assigneeAgentId)?.name
            )
        }
        .listRowInsets(EdgeInsets(top: 6, leading: 16, bottom: 6, trailing: 16))
        .listRowBackground(Theme.background)
        .listRowSeparatorTint(Theme.border)
        .swipeActions(edge: .trailing, allowsFullSwipe: true) {
            Button(role: .destructive) {
                _Concurrency.Task { await data.deleteTask(task) }
            } label: {
                SwiftUI.Label("Delete", systemImage: "trash")
            }
        }
        .swipeActions(edge: .leading) {
            Button {
                _Concurrency.Task { await data.toggleDone(task) }
            } label: {
                SwiftUI.Label(task.status == .done ? "Reopen" : "Done",
                              systemImage: task.status == .done ? "arrow.uturn.backward" : "checkmark")
            }
            .tint(Theme.status(.done))
        }
    }

    // MARK: - Toolbar

    @ToolbarContentBuilder
    private var toolbarContent: some ToolbarContent {
        ToolbarItem(placement: .principal) {
            projectTitleMenu
        }
        ToolbarItem(placement: .topBarLeading) {
            Button {
                withAnimation(.snappy) {
                    searching.toggle()
                    if searching { searchFocused = true } else { searchText = "" }
                }
            } label: {
                Image(systemName: searching ? "xmark" : "magnifyingglass")
            }
            .accessibilityLabel(searching ? "Close search" : "Search")
        }
        // The bot of the selected project: its channel.
        if let project = data.selectedProject {
            ToolbarItem(placement: .topBarTrailing) {
                NavigationLink {
                    ChannelView(project: project).hidesTabBar()
                } label: {
                    Image(systemName: "bubble.left.and.bubble.right")
                }
                .accessibilityLabel("Bot")
            }
        }
        ToolbarItem(placement: .topBarTrailing) {
            Button {
                showCreate = true
            } label: {
                Image(systemName: "plus")
            }
            .accessibilityLabel("New issue")
        }
    }

    /// The title: the chosen project, or all issues. A tap switches it.
    private var projectTitleMenu: some View {
        Menu {
            Picker("Project", selection: Binding(
                get: { data.query.noProject ? "none" : (data.query.projectId ?? "all") },
                set: { key in
                    switch key {
                    case "all": selectProject(nil, none: false)
                    case "none": selectProject(nil, none: true)
                    default: selectProject(key, none: false)
                    }
                }
            )) {
                SwiftUI.Label("All issues", systemImage: "square.stack").tag("all")
                SwiftUI.Label("No project", systemImage: "circle.dashed").tag("none")
            }
            .pickerStyle(.inline)
            Picker("Projects", selection: Binding(
                get: { data.query.projectId ?? "" },
                set: { selectProject($0, none: false) }
            )) {
                ForEach(data.projects.filter { !$0.isArchived }) { project in
                    SwiftUI.Label { Text(project.name) } icon: {
                        MenuIcon.image(ProjectDot(color: project.color, icon: project.icon, size: 16),
                                       scheme: colorScheme, scale: displayScale)
                    }
                    .tag(project.id)
                }
            }
            .pickerStyle(.inline)
        } label: {
            HStack(spacing: 6) {
                if let p = data.selectedProject {
                    ProjectDot(color: p.color, icon: p.icon, size: 10)
                }
                Text(navTitle)
                    .font(.headline)
                    .foregroundStyle(Theme.textPrimary)
                    .lineLimit(1)
                Image(systemName: "chevron.down")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(Theme.textSecondary)
            }
        }
        .accessibilityLabel("Project: \(navTitle)")
    }

    private var searchField: some View {
        HStack(spacing: 8) {
            Image(systemName: "magnifyingglass")
                .foregroundStyle(Theme.textSecondary)
            TextField("", text: $searchText, prompt: Text("Search issues").foregroundColor(Theme.textSecondary.opacity(0.7)))
                .foregroundStyle(Theme.textPrimary)
                .focused($searchFocused)
                .submitLabel(.search)
                .autocorrectionDisabled()
            if !searchText.isEmpty {
                Button {
                    searchText = ""
                } label: {
                    Image(systemName: "xmark.circle.fill").foregroundStyle(Theme.textSecondary)
                }
            }
        }
        .padding(.horizontal, 12)
        .frame(height: 38)
        .background(Theme.panel, in: Capsule())
        .overlay(Capsule().strokeBorder(Theme.border))
        .padding(.horizontal, 16)
        .padding(.top, 8)
        .background(Theme.background)
        .transition(.move(edge: .top).combined(with: .opacity))
    }

    private func selectProject(_ id: String?, none: Bool) {
        data.query.projectId = id
        data.query.noProject = none
        refresh()
    }

    // MARK: - Helpers

    private var navTitle: String {
        if data.query.noProject { return "No Project" }
        if let p = data.selectedProject { return p.name }
        return "All issues"
    }

    private var emptyMessage: String {
        if !data.query.search.isEmpty { return "No issues match your search." }
        if data.query.status != nil { return "No issues with this status." }
        return "Create your first issue with the + button."
    }

    private func refresh() {
        _Concurrency.Task { await data.refreshTasks() }
    }

    // Lightweight debounce so typing doesn't spam the API.
    @State private var debounceTask: _Concurrency.Task<Void, Never>?
    private func debounceRefresh() {
        debounceTask?.cancel()
        debounceTask = _Concurrency.Task {
            try? await _Concurrency.Task.sleep(nanoseconds: 350_000_000)
            if !_Concurrency.Task.isCancelled {
                await data.refreshTasks()
            }
        }
    }
}

// MARK: - Filter bar

/// The filters and the sort in one row: status, priority, sort, and clear.
private struct FilterBar: View {
    @Environment(AppStore.self) private var store
    private var data: TaskStore { store.data }

    private var filtered: Bool { data.query.status != nil || data.query.priority != nil }

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                statusMenu
                priorityMenu
                sortMenu
                if filtered {
                    Button {
                        data.query.status = nil
                        data.query.priority = nil
                        refresh()
                    } label: {
                        Image(systemName: "xmark")
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(Theme.textSecondary)
                            .frame(width: 30, height: 30)
                            .background(Theme.panel, in: Circle())
                            .overlay(Circle().strokeBorder(Theme.border))
                    }
                    .accessibilityLabel("Clear filters")
                }
            }
            .padding(.horizontal, 16)
        }
        .padding(.vertical, 8)
        .background(Theme.background)
    }

    private func chip<Icon: View>(_ text: String, active: Bool, @ViewBuilder icon: () -> Icon) -> some View {
        HStack(spacing: 5) {
            icon()
            Text(text).lineLimit(1)
            Image(systemName: "chevron.down").font(.system(size: 9, weight: .semibold))
        }
        .font(.caption.weight(.medium))
        .foregroundStyle(active ? Theme.textPrimary : Theme.textSecondary)
        .padding(.horizontal, 11)
        .frame(height: 30)
        .background(active ? Theme.accent.opacity(0.18) : Theme.panel, in: Capsule())
        .overlay(Capsule().strokeBorder(active ? Theme.accent.opacity(0.6) : Theme.border))
    }

    private var statusMenu: some View {
        Menu {
            StatusFilterMenuItems(selection: Binding(
                get: { data.query.status },
                set: { data.query.status = $0; refresh() }
            ))
        } label: {
            if let status = data.query.status {
                chip(status.title, active: true) { StatusIcon(status: status, size: 11) }
            } else {
                chip("Status", active: false) { Image(systemName: "circle.dashed") }
            }
        }
    }

    private var priorityMenu: some View {
        Menu {
            PriorityFilterMenuItems(selection: Binding(
                get: { data.query.priority },
                set: { data.query.priority = $0; refresh() }
            ))
        } label: {
            if let priority = data.query.priority {
                chip(priority.title, active: true) { PriorityIndicator(priority: priority) }
            } else {
                chip("Priority", active: false) { Image(systemName: "chart.bar") }
            }
        }
    }

    private var sortMenu: some View {
        Menu {
            Picker("Sort by", selection: Binding(
                get: { data.query.sortBy },
                set: { data.query.sortBy = $0; refresh() }
            )) {
                ForEach(TaskQuery.SortBy.allCases) {
                    SwiftUI.Label($0.title, systemImage: $0.symbolName).tag($0)
                }
            }
            Divider()
            Picker("Direction", selection: Binding(
                get: { data.query.sortDir },
                set: { data.query.sortDir = $0; refresh() }
            )) {
                ForEach(TaskQuery.SortDir.allCases) {
                    SwiftUI.Label($0.title, systemImage: $0 == .asc ? "arrow.up" : "arrow.down").tag($0)
                }
            }
        } label: {
            chip(data.query.sortBy.title, active: false) {
                Image(systemName: data.query.sortDir == .asc ? "arrow.up" : "arrow.down")
            }
        }
        .accessibilityLabel("Sort")
    }

    private func refresh() {
        _Concurrency.Task { await data.refreshTasks() }
    }
}

// MARK: - Task row

struct TaskRow: View {
    let task: Task
    let projectName: String?
    var agentName: String? = nil

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            PriorityIndicator(priority: task.priority)
                .padding(.top, 2)

            StatusIcon(status: task.status)
                .padding(.top, 1)

            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text(task.identifier)
                        .font(.system(.caption, design: .monospaced))
                        .foregroundStyle(Theme.textSecondary)
                    if let projectName {
                        Text("· \(projectName)")
                            .font(.caption)
                            .foregroundStyle(Theme.textSecondary)
                            .lineLimit(1)
                    }
                    if task.assigneeAgentId != nil {
                        HStack(spacing: 3) {
                            Image(systemName: "cpu")
                                .font(.system(size: 9))
                            Text(agentName ?? "Agent")
                                .font(.caption2.weight(.medium))
                                .lineLimit(1)
                        }
                        .foregroundStyle(Theme.accent)
                    }
                    // A project task or directly assigned agent task has an active room.
                    if task.projectId != nil || task.assigneeAgentId != nil {
                        if !task.state.isEmpty {
                            Text("· \(task.state)")
                                .font(.caption)
                                .foregroundStyle(Theme.textSecondary)
                                .lineLimit(1)
                        }
                        Spacer(minLength: 4)
                        Text(task.roomStatus.title)
                            .font(.caption2.weight(.medium))
                            .foregroundStyle(Theme.roomStatus(task.roomStatus))
                            .accessibilityLabel("Room: \(task.roomStatus.title)")
                    }
                }

                Text(task.title)
                    .font(.callout)
                    .foregroundStyle(task.status == .canceled ? Theme.textSecondary : Theme.textPrimary)
                    .strikethrough(task.status == .canceled, color: Theme.textSecondary)
                    .lineLimit(2)

                if !task.labels.isEmpty || task.dueDate != nil {
                    HStack(spacing: 6) {
                        ForEach(task.labels.prefix(3)) { LabelChip(label: $0) }
                        if let due = task.dueDateDisplay {
                            HStack(spacing: 3) {
                                Image(systemName: "calendar")
                                    .font(.system(size: 9))
                                Text(due)
                                    .font(.caption2)
                            }
                            .foregroundStyle(Theme.textSecondary)
                        }
                    }
                }
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, 4)
        .contentShape(Rectangle())
    }
}

// MARK: - Status groups

/// A group of the issue list: the issues of one status, or of one state of
/// the project when the list shows one project.
struct IssueGroup: Identifiable {
    /// The status, or the id of the state.
    let id: String
    let title: String
    let category: TaskStatus
    /// The state, when the group is one state of a project.
    let stateId: String?
    let tasks: [Task]
}

extension TaskStatus {
    /// The order of the groups of a list: active work first, then what is
    /// planned, then what is closed (as Linear lists them).
    static let groupOrder: [TaskStatus] = [.inProgress, .todo, .backlog, .done, .canceled]

    var groupRank: Int { Self.groupOrder.firstIndex(of: self) ?? Self.groupOrder.count }
}

/// Splits the issues into groups by status, keeping their order inside a
/// group (the order of the sort). With the states of a project, a group is
/// one state. Empty groups are left out.
func issueGroups(_ tasks: [Task], states: [ProjectState] = []) -> [IssueGroup] {
    if !states.isEmpty {
        let ordered = states.sorted {
            ($0.category.groupRank, $0.position) < ($1.category.groupRank, $1.position)
        }
        let known = Set(states.map(\.id))
        var groups = ordered.map { state in
            IssueGroup(id: state.id, title: state.name, category: state.category,
                       stateId: state.id, tasks: tasks.filter { $0.stateId == state.id })
        }
        // An issue whose state is not known yet still shows, under its status.
        let rest = tasks.filter { !known.contains($0.stateId ?? "") }
        if !rest.isEmpty {
            groups += issueGroups(rest).map {
                IssueGroup(id: "status-\($0.id)", title: $0.title, category: $0.category,
                           stateId: nil, tasks: $0.tasks)
            }
        }
        return groups.filter { !$0.tasks.isEmpty }
    }
    let drafts = tasks.filter { $0.status == .backlog && $0.state == "Draft" }
    var groups = TaskStatus.groupOrder.compactMap { status -> IssueGroup? in
        let items = tasks.filter { $0.status == status && !(status == .backlog && $0.state == "Draft") }
        return items.isEmpty ? nil : IssueGroup(id: status.rawValue, title: status.title,
                                                category: status, stateId: nil, tasks: items)
    }
    if !drafts.isEmpty {
        let index = groups.firstIndex { $0.category.groupRank > TaskStatus.backlog.groupRank } ?? groups.endIndex
        groups.insert(IssueGroup(id: "draft", title: "Draft", category: .backlog,
                                 stateId: nil, tasks: drafts), at: index)
    }
    return groups
}

/// Draft and closed groups start folded. The state lives in @State, so a toggle inside
/// withAnimation animates the rows in and out; UserDefaults only keeps it.
struct FoldedIssueGroups: DynamicProperty {
    private static let key = "issues.foldedGroups"

    @State private var overrides: [String: Bool] = Self.load()

    private static func load() -> [String: Bool] {
        guard let raw = UserDefaults.standard.string(forKey: key) else { return [:] }
        return (try? JSONDecoder().decode([String: Bool].self, from: Data(raw.utf8))) ?? [:]
    }

    func isFolded(_ group: IssueGroup) -> Bool {
        let draft = group.category == .backlog && group.title == "Draft"
        return overrides[group.id] ?? (draft || group.category == .done || group.category == .canceled)
    }

    func toggle(_ group: IssueGroup) {
        overrides[group.id] = !isFolded(group)
        if let data = try? JSONEncoder().encode(overrides) {
            UserDefaults.standard.set(String(decoding: data, as: UTF8.self), forKey: Self.key)
        }
    }
}

/// Where a new issue goes: the group whose + was tapped.
struct NewIssueTarget: Identifiable {
    let status: TaskStatus
    let stateId: String?
    var id: String { stateId ?? status.rawValue }
}

/// The header of a group: a tap folds it; + creates an issue in it.
struct IssueGroupHeader: View {
    let group: IssueGroup
    let folded: Bool
    let onToggle: () -> Void
    var onCreate: (() -> Void)?

    var body: some View {
        HStack(spacing: 8) {
            Button(action: onToggle) {
                HStack(spacing: 8) {
                    StatusIcon(status: group.category, size: 14)
                    Text(group.title)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(Theme.textPrimary)
                        .lineLimit(1)
                    Text("\(group.tasks.count)")
                        .font(.subheadline)
                        .monospacedDigit()
                        .foregroundStyle(Theme.textSecondary)
                    Image(systemName: "chevron.right")
                        .font(.caption2.weight(.semibold))
                        .foregroundStyle(Theme.textSecondary)
                        .rotationEffect(.degrees(folded ? 0 : 90))
                    Spacer(minLength: 0)
                }
                .contentShape(Rectangle())
            }
            // No pressed state: the borderless style dimmed the title for a
            // moment on every tap, which read as a flash.
            .buttonStyle(UndimmedButtonStyle())
            .accessibilityLabel("\(group.title), \(group.tasks.count) issues")
            .accessibilityValue(folded ? "Collapsed" : "Expanded")

            if let onCreate {
                Button(action: onCreate) {
                    Image(systemName: "plus")
                        .font(.body.weight(.medium))
                        .foregroundStyle(Theme.textSecondary)
                        .frame(width: 28, height: 28)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .accessibilityLabel("New issue in \(group.title)")
            }
        }
        .textCase(nil)
        .frame(minHeight: 36)
    }
}

extension View {
    /// A plain list whose status groups sit close together, as in Linear:
    /// no gap between sections and no minimum header height (the defaults
    /// spaced collapsed groups about 80pt apart).
    func issueGroupListStyle() -> some View {
        self
            .listStyle(.plain)
            .listSectionSpacing(0)
            .environment(\.defaultMinListHeaderHeight, 0)
    }
}

/// A button that keeps its label as it is while pressed.
struct UndimmedButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label.contentShape(Rectangle())
    }
}
