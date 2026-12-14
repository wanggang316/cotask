import SwiftUI

/// Callers supply the agents they can offer and keep their existing binding values.
struct AgentPicker: View {
    let title: String
    let agents: [Agent]
    @Binding var selection: String
    var emptyTitle: String?
    var isHandler = false
    var titleColor = Theme.textPrimary
    @State private var presented = false

    func value(for agent: Agent) -> String {
        isHandler ? "agent:\(agent.id)" : agent.id
    }

    var selected: Agent? { agents.first { value(for: $0) == selection } }

    func selectedDevice(in groups: [MachineGroup]) -> String? {
        guard let selected, agents.contains(where: { $0.id != selected.id && $0.label == selected.label }) else {
            return nil
        }
        return groups.first { group in group.agents.contains { $0.id == selected.id } }?.displayName
    }

    private var otherTitle: String {
        if selection.isEmpty { return emptyTitle ?? "Agent" }
        if isHandler && selection == "owner" { return "Owner" }
        return "An agent that is not available"
    }

    var body: some View {
        let groups = MachineGroup.group(runtimes: [], agents: agents)
        Button { presented = true } label: {
            HStack(spacing: 8) {
                if emptyTitle != nil {
                    Text(title).foregroundStyle(titleColor)
                    Spacer(minLength: 4)
                }
                if let selected {
                    AgentIconTile(provider: selected.provider, size: 24, circle: true)
                    VStack(alignment: .leading, spacing: 1) {
                        Text(selected.label)
                            .foregroundStyle(Theme.textPrimary)
                            .accessibilityLabel(Text(selected.spokenLabel))
                        if let device = selectedDevice(in: groups) {
                            Text(device)
                                .font(.caption).foregroundStyle(Theme.textSecondary)
                        }
                    }
                } else {
                    Text(otherTitle).foregroundStyle(Theme.textSecondary)
                }
                Image(systemName: "chevron.up.chevron.down")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(Theme.textSecondary)
            }
            .contentShape(Rectangle())
        }
        .sheet(isPresented: $presented) {
            NavigationStack {
                List {
                    if let emptyTitle {
                        Section {
                            option("") { Text(emptyTitle) }
                            if isHandler { option("owner") { Text("Owner") } }
                            if selected == nil && !selection.isEmpty && !(isHandler && selection == "owner") {
                                option(selection) { Text(otherTitle) }
                            }
                        }
                    }
                    ForEach(groups) { machine in
                        let status = machine.sharedStatus
                        Section {
                            ForEach(machine.agents) { agent in
                                option(value(for: agent)) {
                                    AgentRow(agent: agent, showStatus: status == nil)
                                }
                            }
                        } header: {
                            HStack {
                                Image(systemName: machine.symbolName)
                                Text(machine.displayName).fontWeight(.semibold)
                                Spacer()
                                if let status { Text(status) }
                            }
                            .textCase(nil)
                        }
                    }
                }
                .navigationTitle(title)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) {
                        Button("Cancel") { presented = false }
                    }
                }
            }
        }
    }

    private func option<Content: View>(_ value: String, @ViewBuilder content: () -> Content) -> some View {
        Button {
            presented = false
            if value != selection { selection = value }
        } label: {
            HStack {
                content()
                Spacer(minLength: 4)
                if value == selection {
                    Image(systemName: "checkmark").foregroundStyle(Theme.accent)
                }
            }
            .foregroundStyle(Theme.textPrimary)
            .contentShape(Rectangle())
        }
        .accessibilityAddTraits(value == selection ? .isSelected : [])
    }
}
