import SwiftUI

/// Projects list. Selecting a project filters the Inbox to that project. Also
/// supports creating and deleting projects.
struct ProjectsView: View {
    @Environment(AppStore.self) private var store
    var onSelectProject: () -> Void

    @State private var showCreate = false
    /// The project whose workflow is open.
    @State private var workflowProject: Project?
    /// The project whose channel is open.
    @State private var channelProject: Project?
    /// The project whose name, color and icon are being edited.
    @State private var editingProject: Project?

    private var data: TaskStore { store.data }

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                content
            }
            .navigationTitle("Projects")
            .navigationBarTitleDisplayMode(.large)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button { showCreate = true } label: { Image(systemName: "plus") }
                }
            }
            .sheet(isPresented: $showCreate) {
                CreateProjectView()
            }
            .sheet(item: $editingProject) { project in
                EditProjectView(project: project)
            }
            .navigationDestination(item: $workflowProject) { project in
                WorkflowView(projectId: project.id)
            }
            .navigationDestination(item: $channelProject) { project in
                ChannelView(project: project)
            }
            .task {
                if data.projects.isEmpty { await data.reloadProjects() }
            }
        }
    }

    @ViewBuilder
    private var content: some View {
        if data.projects.isEmpty && !data.isLoading {
            ScrollView {
                EmptyStateView(
                    icon: "folder.badge.plus",
                    title: "No projects",
                    message: "Create a project to group your issues."
                )
                .padding(.top, 60)
            }
            .refreshable { await data.reloadProjects() }
        } else {
            List {
                Section {
                    ForEach(data.projects.filter { !$0.isArchived }) { project in
                        projectRow(project)
                    }
                }
                let archived = data.projects.filter { $0.isArchived }
                if !archived.isEmpty {
                    Section("Archived") {
                        ForEach(archived) { projectRow($0) }
                    }
                }
            }
            .listStyle(.insetGrouped)
            .scrollContentBackground(.hidden)
            .background(Theme.background)
            .refreshable { await data.reloadProjects() }
        }
    }

    private func projectRow(_ project: Project) -> some View {
        Button {
            data.query.projectId = project.id
            data.query.noProject = false
            _Concurrency.Task { await data.refreshTasks() }
            onSelectProject()
        } label: {
            HStack(spacing: 12) {
                ProjectDot(color: project.color, icon: project.icon, size: 12)
                    .frame(width: 22)
                VStack(alignment: .leading, spacing: 2) {
                    Text(project.name)
                        .font(.callout.weight(.medium))
                        .foregroundStyle(Theme.textPrimary)
                    HStack(spacing: 6) {
                        Text(project.key)
                            .font(.system(.caption, design: .monospaced))
                            .foregroundStyle(Theme.textSecondary)
                        if !project.description.isEmpty {
                            Text("· \(project.description)")
                                .font(.caption)
                                .foregroundStyle(Theme.textSecondary)
                                .lineLimit(1)
                        }
                    }
                }
                Spacer()
                // The channel of the bot of the project.
                Button {
                    channelProject = project
                } label: {
                    Image(systemName: "bubble.left.and.bubble.right")
                        .font(.callout)
                        .foregroundStyle(Theme.accent)
                        .frame(width: 32, height: 32)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.borderless)
                .accessibilityLabel("Bot of \(project.name)")
                Text("\(project.taskCounter)")
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(Theme.textSecondary)
                Image(systemName: "chevron.right")
                    .font(.caption)
                    .foregroundStyle(Theme.textSecondary)
            }
            .padding(.vertical, 4)
            .contentShape(Rectangle())
        }
        .listRowBackground(Theme.panel)
        .contextMenu {
            Button {
                editingProject = project
            } label: {
                SwiftUI.Label("Edit", systemImage: "pencil")
            }
            Button {
                channelProject = project
            } label: {
                SwiftUI.Label("Bot", systemImage: "bubble.left.and.bubble.right")
            }
            Button {
                workflowProject = project
            } label: {
                SwiftUI.Label("Workflow", systemImage: "point.3.connected.trianglepath.dotted")
            }
        }
        .swipeActions(edge: .leading) {
            Button {
                workflowProject = project
            } label: {
                SwiftUI.Label("Workflow", systemImage: "point.3.connected.trianglepath.dotted")
            }
            .tint(Theme.accent)
            Button {
                channelProject = project
            } label: {
                SwiftUI.Label("Bot", systemImage: "bubble.left.and.bubble.right")
            }
            .tint(Theme.warmAccent)
        }
        .swipeActions(edge: .trailing) {
            Button(role: .destructive) {
                _Concurrency.Task { await data.deleteProject(project) }
            } label: {
                SwiftUI.Label("Delete", systemImage: "trash")
            }
            Button {
                editingProject = project
            } label: {
                SwiftUI.Label("Edit", systemImage: "pencil")
            }
            .tint(Theme.textSecondary)
        }
    }
}

/// Sheet to create a new project.
struct CreateProjectView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var name = ""
    @State private var key = ""
    @State private var description = ""
    @State private var color = "#3B6FE0"
    @State private var submitting = false

    private let palette = ["#3B6FE0", "#D97757", "#5A82D6", "#5E9E6E", "#E5A04B", "#E0C44A", "#B07AD8", "#4AB0B0"]

    private var data: TaskStore { store.data }

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                ScrollView {
                    VStack(alignment: .leading, spacing: 18) {
                        VStack(alignment: .leading, spacing: 8) {
                            FieldLabel("Name")
                            TextField("", text: $name, prompt: Text("Project name").foregroundColor(Theme.textSecondary.opacity(0.6)))
                                .foregroundStyle(Theme.textPrimary)
                                .padding(12).panel()
                        }

                        VStack(alignment: .leading, spacing: 8) {
                            FieldLabel("Key (optional, 1–6 letters/digits)")
                            TextField("", text: $key, prompt: Text("AUTO").foregroundColor(Theme.textSecondary.opacity(0.6)))
                                .textInputAutocapitalization(.characters)
                                .autocorrectionDisabled()
                                .foregroundStyle(Theme.textPrimary)
                                .padding(12).panel()
                                .onChange(of: key) { _, v in
                                    key = String(v.uppercased().filter { $0.isLetter || $0.isNumber }.prefix(6))
                                }
                        }

                        VStack(alignment: .leading, spacing: 8) {
                            FieldLabel("Description")
                            TextField("", text: $description, prompt: Text("Optional").foregroundColor(Theme.textSecondary.opacity(0.6)), axis: .vertical)
                                .lineLimit(2...5)
                                .foregroundStyle(Theme.textPrimary)
                                .padding(12).panel()
                        }

                        VStack(alignment: .leading, spacing: 8) {
                            FieldLabel("Color")
                            HStack(spacing: 12) {
                                ForEach(palette, id: \.self) { hex in
                                    Circle()
                                        .fill(Color(hex: hex))
                                        .frame(width: 28, height: 28)
                                        .overlay(
                                            Circle().strokeBorder(Theme.textPrimary, lineWidth: color == hex ? 2 : 0)
                                        )
                                        .onTapGesture { color = hex }
                                }
                            }
                        }

                        if let error = data.errorMessage {
                            ErrorBanner(message: error) { data.errorMessage = nil }
                                .padding(.horizontal, -16)
                        }
                    }
                    .padding(16)
                }
            }
            .navigationTitle("New project")
            .navigationBarTitleDisplayMode(.inline)
            .toolbarBackground(Theme.surface, for: .navigationBar)
            .toolbarBackground(.visible, for: .navigationBar)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button {
                        submit()
                    } label: {
                        if submitting { ProgressView() } else { Text("Create").bold() }
                    }
                    .disabled(name.trimmingCharacters(in: .whitespaces).isEmpty || submitting)
                }
            }
        }
        .presentationDragIndicator(.visible)
    }

    private func submit() {
        submitting = true
        let req = ProjectCreateRequest(
            key: key,
            name: name.trimmingCharacters(in: .whitespacesAndNewlines),
            description: description,
            color: color,
            icon: ""
        )
        _Concurrency.Task {
            let ok = await data.createProject(req)
            submitting = false
            if ok { dismiss() }
        }
    }
}
