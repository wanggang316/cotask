import SwiftUI

/// Main issues list with status filter, project filter, search and sort.
struct IssuesListView: View {
    @Environment(AppStore.self) private var store
    @State private var showCreate = false
    @State private var searchText = ""

    private var data: TaskStore { store.data }

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                content
            }
            .navigationTitle(navTitle)
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(Theme.surface, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar { toolbarContent }
            .searchable(text: $searchText, placement: .navigationBarDrawer(displayMode: .always), prompt: "Search issues")
            .onChange(of: searchText) { _, newValue in
                data.query.search = newValue
                debounceRefresh()
            }
            .sheet(isPresented: $showCreate) {
                CreateTaskView()
            }
        }
    }

    @ViewBuilder
    private var content: some View {
        VStack(spacing: 0) {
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

    private var taskList: some View {
        List {
            ForEach(data.tasks) { task in
                ZStack {
                    NavigationLink(value: task.id) { EmptyView() }.opacity(0)
                    TaskRow(task: task, projectName: data.projectName(for: task.projectId))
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
        }
        .listStyle(.plain)
        .scrollContentBackground(.hidden)
        .background(Theme.background)
        .navigationDestination(for: String.self) { id in
            TaskDetailView(taskId: id).hidesTabBar()
        }
        .navigationDestination(for: RoomRoute.self) { route in
            RoomView(taskId: route.taskId) { data.taskChanged($0) }
                .hidesTabBar()
        }
        .refreshable { await data.refreshTasks() }
    }

    // MARK: - Toolbar

    @ToolbarContentBuilder
    private var toolbarContent: some ToolbarContent {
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
            sortMenu
        }
        ToolbarItem(placement: .topBarTrailing) {
            Button {
                showCreate = true
            } label: {
                Image(systemName: "plus")
            }
        }
    }

    private var sortMenu: some View {
        Menu {
            Picker("Sort by", selection: Binding(
                get: { data.query.sortBy },
                set: { data.query.sortBy = $0; refresh() }
            )) {
                ForEach(TaskQuery.SortBy.allCases) { Text($0.title).tag($0) }
            }
            Divider()
            Picker("Direction", selection: Binding(
                get: { data.query.sortDir },
                set: { data.query.sortDir = $0; refresh() }
            )) {
                ForEach(TaskQuery.SortDir.allCases) { Text($0.title).tag($0) }
            }
        } label: {
            Image(systemName: "arrow.up.arrow.down")
        }
    }

    // MARK: - Helpers

    private var navTitle: String {
        if data.query.noProject { return "No Project" }
        if let p = data.selectedProject { return p.name }
        return "Inbox"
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

/// Horizontal status chips + project picker menu.
private struct FilterBar: View {
    @Environment(AppStore.self) private var store
    private var data: TaskStore { store.data }

    var body: some View {
        VStack(spacing: 8) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    statusChip(nil, label: "All")
                    ForEach(TaskStatus.allCases) { statusChip($0, label: $0.title) }
                }
                .padding(.horizontal, 16)
            }

            HStack {
                projectMenu
                Spacer()
                if data.query.priority != nil || data.query.projectId != nil || data.query.noProject || data.query.status != nil {
                    Button {
                        data.query.status = nil
                        data.query.priority = nil
                        data.query.projectId = nil
                        data.query.noProject = false
                        _Concurrency.Task { await data.refreshTasks() }
                    } label: {
                        SwiftUI.Label("Clear", systemImage: "xmark.circle.fill")
                            .font(.caption)
                            .foregroundStyle(Theme.textSecondary)
                    }
                }
                priorityMenu
            }
            .padding(.horizontal, 16)
        }
        .padding(.vertical, 8)
        .background(Theme.surface)
    }

    private func statusChip(_ status: TaskStatus?, label: String) -> some View {
        let selected = data.query.status == status
        return Button {
            data.query.status = status
            _Concurrency.Task { await data.refreshTasks() }
        } label: {
            HStack(spacing: 5) {
                if let status { StatusIcon(status: status, size: 12) }
                Text(label)
                    .font(.caption.weight(.medium))
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(selected ? Theme.accent.opacity(0.25) : Theme.panel)
            .foregroundStyle(selected ? Theme.textPrimary : Theme.textSecondary)
            .clipShape(Capsule())
            .overlay(Capsule().strokeBorder(selected ? Theme.accent : Theme.border))
        }
    }

    private var projectMenu: some View {
        Menu {
            Button {
                data.query.projectId = nil
                data.query.noProject = false
                refresh()
            } label: { menuRow("All projects", selected: data.query.projectId == nil && !data.query.noProject) }

            Button {
                data.query.projectId = nil
                data.query.noProject = true
                refresh()
            } label: { menuRow("No project", selected: data.query.noProject) }

            Divider()

            ForEach(data.projects.filter { !$0.isArchived }) { project in
                Button {
                    data.query.projectId = project.id
                    data.query.noProject = false
                    refresh()
                } label: {
                    menuRow("\(project.key) · \(project.name)", selected: data.query.projectId == project.id)
                }
            }
        } label: {
            HStack(spacing: 6) {
                Image(systemName: "folder")
                Text(projectLabel)
                Image(systemName: "chevron.down").font(.caption2)
            }
            .font(.caption.weight(.medium))
            .foregroundStyle(Theme.textSecondary)
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(Theme.panel)
            .clipShape(Capsule())
            .overlay(Capsule().strokeBorder(Theme.border))
        }
    }

    private var priorityMenu: some View {
        Menu {
            Button {
                data.query.priority = nil
                refresh()
            } label: { menuRow("Any priority", selected: data.query.priority == nil) }
            Divider()
            ForEach(Priority.allCases.reversed()) { p in
                Button {
                    data.query.priority = p
                    refresh()
                } label: { menuRow(p.title, selected: data.query.priority == p) }
            }
        } label: {
            HStack(spacing: 6) {
                Image(systemName: "flag")
                Text(data.query.priority?.title ?? "Priority")
                Image(systemName: "chevron.down").font(.caption2)
            }
            .font(.caption.weight(.medium))
            .foregroundStyle(Theme.textSecondary)
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(Theme.panel)
            .clipShape(Capsule())
            .overlay(Capsule().strokeBorder(Theme.border))
        }
    }

    private var projectLabel: String {
        if data.query.noProject { return "No project" }
        if let p = data.selectedProject { return p.key }
        return "All projects"
    }

    @ViewBuilder
    private func menuRow(_ title: String, selected: Bool) -> some View {
        if selected {
            SwiftUI.Label(title, systemImage: "checkmark")
        } else {
            Text(title)
        }
    }

    private func refresh() {
        _Concurrency.Task { await data.refreshTasks() }
    }
}

// MARK: - Task row

struct TaskRow: View {
    let task: Task
    let projectName: String?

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
                    // A task of a project has a room; show its state and
                    // whether the room needs the person.
                    if task.projectId != nil {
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
