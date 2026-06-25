import SwiftUI

/// Sheet to create a new task. POSTs then the store refreshes the list.
struct CreateTaskView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var title = ""
    @State private var description = ""
    @State private var status: TaskStatus = .backlog
    @State private var priority: Priority = .none
    @State private var projectId: String?
    @State private var hasDueDate = false
    @State private var dueDate = Date()
    @State private var selectedLabelIds: Set<String> = []
    @State private var submitting = false

    private var data: TaskStore { store.data }

    var body: some View {
        NavigationStack {
            ZStack {
                Theme.background.ignoresSafeArea()
                ScrollView {
                    VStack(alignment: .leading, spacing: 18) {
                        section("Title") {
                            TextField("", text: $title, prompt: Text("Issue title").foregroundColor(Theme.textSecondary.opacity(0.6)), axis: .vertical)
                                .foregroundStyle(Theme.textPrimary)
                                .padding(12)
                                .panel()
                        }

                        section("Description") {
                            TextField("", text: $description, prompt: Text("Add details…").foregroundColor(Theme.textSecondary.opacity(0.6)), axis: .vertical)
                                .lineLimit(3...8)
                                .foregroundStyle(Theme.textPrimary)
                                .padding(12)
                                .panel()
                        }

                        HStack(spacing: 12) {
                            statusPicker
                            priorityPicker
                        }

                        section("Project") {
                            projectPicker
                        }

                        if !data.labels.isEmpty {
                            section("Labels") {
                                FlowLayout(spacing: 8) {
                                    ForEach(data.labels) { label in
                                        labelToggle(label)
                                    }
                                }
                            }
                        }

                        section("Due date") {
                            VStack(spacing: 8) {
                                Toggle(isOn: $hasDueDate) {
                                    Text("Set a due date").foregroundStyle(Theme.textPrimary)
                                }
                                .tint(Theme.accent)
                                if hasDueDate {
                                    DatePicker("", selection: $dueDate, displayedComponents: .date)
                                        .datePickerStyle(.graphical)
                                        .tint(Theme.accent)
                                }
                            }
                            .padding(12)
                            .panel()
                        }

                        if let error = data.errorMessage {
                            ErrorBanner(message: error) { data.errorMessage = nil }
                                .padding(.horizontal, -16)
                        }
                    }
                    .padding(16)
                }
            }
            .navigationTitle("New issue")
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
                    .disabled(title.trimmingCharacters(in: .whitespaces).isEmpty || submitting)
                }
            }
            .onAppear {
                // Default to the currently filtered project, if any.
                if projectId == nil, let pid = data.query.projectId {
                    projectId = pid
                }
            }
        }
        .presentationDragIndicator(.visible)
    }

    // MARK: - Sections

    @ViewBuilder
    private func section<Content: View>(_ title: String, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            FieldLabel(title)
            content()
        }
    }

    private var statusPicker: some View {
        VStack(alignment: .leading, spacing: 8) {
            FieldLabel("Status")
            Menu {
                ForEach(TaskStatus.allCases) { s in
                    Button { status = s } label: {
                        SwiftUI.Label(s.title, systemImage: s.symbolName)
                    }
                }
            } label: {
                HStack(spacing: 8) {
                    StatusIcon(status: status, size: 14)
                    Text(status.title).foregroundStyle(Theme.textPrimary)
                    Spacer()
                    Image(systemName: "chevron.up.chevron.down").font(.caption2).foregroundStyle(Theme.textSecondary)
                }
                .padding(12)
                .panel()
            }
        }
        .frame(maxWidth: .infinity)
    }

    private var priorityPicker: some View {
        VStack(alignment: .leading, spacing: 8) {
            FieldLabel("Priority")
            Menu {
                ForEach(Priority.allCases.reversed()) { p in
                    Button { priority = p } label: { Text(p.title) }
                }
            } label: {
                HStack(spacing: 8) {
                    PriorityIndicator(priority: priority)
                    Text(priority.title).foregroundStyle(Theme.textPrimary).lineLimit(1)
                    Spacer()
                    Image(systemName: "chevron.up.chevron.down").font(.caption2).foregroundStyle(Theme.textSecondary)
                }
                .padding(12)
                .panel()
            }
        }
        .frame(maxWidth: .infinity)
    }

    private var projectPicker: some View {
        Menu {
            Button { projectId = nil } label: {
                if projectId == nil { SwiftUI.Label("No project", systemImage: "checkmark") } else { Text("No project") }
            }
            Divider()
            ForEach(data.projects.filter { !$0.isArchived }) { project in
                Button { projectId = project.id } label: {
                    if projectId == project.id {
                        SwiftUI.Label("\(project.key) · \(project.name)", systemImage: "checkmark")
                    } else {
                        Text("\(project.key) · \(project.name)")
                    }
                }
            }
        } label: {
            HStack(spacing: 8) {
                if let p = data.project(for: projectId) {
                    ProjectDot(color: p.color)
                    Text(p.name).foregroundStyle(Theme.textPrimary)
                } else {
                    Image(systemName: "folder").foregroundStyle(Theme.textSecondary)
                    Text("No project").foregroundStyle(Theme.textSecondary)
                }
                Spacer()
                Image(systemName: "chevron.up.chevron.down").font(.caption2).foregroundStyle(Theme.textSecondary)
            }
            .padding(12)
            .panel()
        }
    }

    private func labelToggle(_ label: Label) -> some View {
        let selected = selectedLabelIds.contains(label.id)
        return Button {
            if selected { selectedLabelIds.remove(label.id) } else { selectedLabelIds.insert(label.id) }
        } label: {
            HStack(spacing: 5) {
                Circle().fill(Theme.custom(label.color)).frame(width: 7, height: 7)
                Text(label.name).font(.caption)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(selected ? Theme.accent.opacity(0.25) : Theme.panel)
            .foregroundStyle(selected ? Theme.textPrimary : Theme.textSecondary)
            .clipShape(Capsule())
            .overlay(Capsule().strokeBorder(selected ? Theme.accent : Theme.border))
        }
    }

    // MARK: - Submit

    private func submit() {
        submitting = true
        let req = TaskCreateRequest(
            title: title.trimmingCharacters(in: .whitespacesAndNewlines),
            description: description,
            status: status.rawValue,
            priority: priority.rawValue,
            projectId: projectId,
            assigneeId: nil,
            estimate: nil,
            dueDate: hasDueDate ? Self.dueDateFormatter.string(from: dueDate) : nil,
            labelIds: Array(selectedLabelIds)
        )
        _Concurrency.Task {
            let ok = await data.createTask(req)
            submitting = false
            if ok { dismiss() }
        }
    }

    /// RFC3339 with fractional seconds, matching the backend's time format.
    private static let dueDateFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
}
