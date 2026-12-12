import HubKit
import SwiftUI

/// What the "Who can use it" row says (the web's wording): the whole family, only the owner, the owner and one or two
/// named people, or the owner and a count.
enum AccessSummary {
    /// The people a `selected` access names, in the order the hub sent them, unknown ids skipped.
    static func names(_ access: ModuleAccess, members: [Member]) -> [String] {
        access.people.compactMap { id in members.first { $0.id == id }?.name }
    }

    static func text(_ access: ModuleAccess, members: [Member]) -> String {
        guard access.mode == .selected else { return String(localized: L.Services.accessAll) }
        let names = names(access, members: members)
        switch names.count {
        case 0: return String(localized: L.Services.accessOnlyYou)
        case 1, 2: return String(localized: L.Services.accessYouAnd(names.joined(separator: ", ")))
        default: return String(localized: L.Services.accessYouAndMore(names.count))
        }
    }
}

/// The owner's "Who can use it" sheet: the whole family, or selected people (the owners always in, ticked and locked).
/// Save asks the hub through `ServicesModel.setAccess` (with the step-up) and closes when it is stored.
struct AccessSheet: View {
    let card: ServiceCard
    let model: ServicesModel

    @Environment(\.dismiss) private var dismiss
    @State private var mode: ModuleAccess.Mode
    @State private var ticked: Set<String>
    @State private var saving = false
    @State private var error: (any Error)?

    init(card: ServiceCard, model: ServicesModel) {
        self.card = card
        self.model = model
        let access = card.module?.access ?? .all
        _mode = State(initialValue: access.mode)
        _ticked = State(initialValue: Set(access.people))
    }

    private var members: [Member] { model.account?.members ?? [] }
    /// The owners come first and are always in; the others are the ones to tick.
    private var owners: [Member] { members.filter { $0.role == .owner }.sorted { $0.you && !$1.you } }
    private var others: [Member] { members.filter { $0.role != .owner } }

    /// What Save would send: the ticked people the family still has, sorted as the hub stores them.
    private var draft: ModuleAccess {
        .init(mode: mode, people: others.map(\.id).filter(ticked.contains).sorted())
    }

    private var unchanged: Bool {
        let stored = card.module?.access ?? .all
        return draft == ModuleAccess(mode: stored.mode, people: stored.people.sorted())
    }

    var body: some View {
        NavigationStack {
            List {
                Section {
                    Picker(selection: $mode) {
                        Text(L.Services.accessAll).tag(ModuleAccess.Mode.all)
                        Text(L.Services.accessSelected).tag(ModuleAccess.Mode.selected)
                    } label: {
                        Text(L.Services.access)
                    }
                    .pickerStyle(.segmented)
                    .labelsHidden()
                    .accessibilityIdentifier("access.mode")
                }
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets())
                if mode == .selected {
                    Section {
                        ForEach(owners) { owner in ownerRow(owner) }
                        ForEach(others) { person in personRow(person) }
                    } header: {
                        Text(L.Services.accessPeople)
                    } footer: {
                        Text(L.Services.accessFooter)
                    }
                }
            }
            .calmAnimation(value: mode)
            .navigationTitle(Text(L.Services.access))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button { dismiss() } label: { Text(L.cancel) }
                        .disabled(saving)
                }
                ToolbarItem(placement: .confirmationAction) {
                    if saving {
                        ProgressView()
                    } else {
                        Button { Task { await save() } } label: { Text(L.Services.save) }
                            .disabled(unchanged)
                            .accessibilityIdentifier("access.save")
                    }
                }
            }
            .errorAlert($error)
        }
        .interactiveDismissDisabled(saving)
        .presentationDetents([.medium, .large])
    }

    /// An owner: ticked and locked, not a control. VoiceOver reads it as selected and dimmed.
    private func ownerRow(_ owner: Member) -> some View {
        Button {} label: {
            HStack(spacing: 12) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: owner.name)
                        .foregroundStyle(Color.primary)
                    Text(L.Services.accessOwner)
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                Spacer(minLength: 8)
                Image(systemName: "checkmark")
                    .foregroundStyle(.secondary)
                Image(systemName: "lock.fill")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
        }
        .buttonStyle(.plain)
        .disabled(true)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isSelected)
        .accessibilityIdentifier("access.owner.\(owner.id)")
    }

    private func personRow(_ person: Member) -> some View {
        let on = ticked.contains(person.id)
        return Button {
            if on { ticked.remove(person.id) } else { ticked.insert(person.id) }
        } label: {
            HStack(spacing: 12) {
                Text(verbatim: person.name)
                    .foregroundStyle(Color.primary)
                Spacer(minLength: 8)
                if on {
                    Image(systemName: "checkmark")
                        .fontWeight(.semibold)
                        .foregroundStyle(Color.accentColor)
                }
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(saving)
        .accessibilityAddTraits(on ? .isSelected : [])
        .accessibilityIdentifier("access.person.\(person.id)")
    }

    private func save() async {
        saving = true
        defer { saving = false }
        if await model.setAccess(card, draft) {
            dismiss()
        } else if let failure = model.error {
            // Shown here, over the sheet, not behind it on the page.
            model.error = nil
            error = failure
        }
    }
}
