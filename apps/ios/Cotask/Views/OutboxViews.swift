import SwiftUI

/// The messages of the person that the server does not have yet, above a
/// composer (ADR 0017): a sending one shows a spinner; one that failed, or
/// may not have arrived, offers Resend and Delete.
struct PendingMessagesView: View {
    let outbox: MessageOutbox?

    var body: some View {
        if let outbox, !outbox.pending.isEmpty || outbox.errorMessage != nil {
            VStack(alignment: .trailing, spacing: 8) {
                ForEach(outbox.pending) { item in
                    row(item, outbox: outbox)
                }
                if let error = outbox.errorMessage {
                    Text(error)
                        .font(.caption2)
                        .foregroundStyle(.red)
                }
            }
            .frame(maxWidth: .infinity, alignment: .trailing)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Unsent messages")
        }
    }

    private func row(_ item: PendingMessage, outbox: MessageOutbox) -> some View {
        HStack(spacing: 4) {
            if item.status == .sending {
                ProgressView().controlSize(.small).frame(width: 44).accessibilityLabel("Sending")
            } else {
                Menu {
                    Button("Resend") { outbox.retry(item) }.disabled(outbox.isSending)
                    Button("Delete", role: .destructive) { outbox.delete(item) }
                } label: {
                    Image(systemName: "exclamationmark.circle.fill")
                        .foregroundStyle(.red)
                        .frame(width: 44, height: 44)
                }
                .accessibilityLabel(item.status == .unknown ? "May not have been sent" : "Not sent")
            }
            MyBubble(text: item.text) { EmptyView() }
        }
    }
}
