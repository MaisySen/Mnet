import SwiftUI
import UIKit

// This iPhone's page, one of my other devices, notices and history. The
// words are the approved prototype's (SharingView.swift, Access.swift), for an
// iPhone: nobody can open it, so it is only ever seen.

// Why nobody can open an iPhone.
struct IPhoneCard: View {
    var text = SharingWords.iPhoneText

    var body: some View {
        SymbolRow(width: 32, spacing: 12, alignment: .top) {
            Image(systemName: "iphone.slash").font(.title3).foregroundStyle(Ink.muted).accessibilityHidden(true)
        } content: {
            VStack(alignment: .leading, spacing: 4) {
                Text(SharingWords.iPhoneTitle).font(.headline)
                Text(text).font(.subheadline).foregroundStyle(Ink.muted)
            }
        }
        .padding(.vertical, 4)
        .accessibilityElement(children: .combine)
    }
}

// Who a grant or a choice is for: a person's initial, or what it is.
struct TargetMark: View {
    let kind: String
    let target: String
    let name: String
    var platform = ""

    var body: some View {
        if kind == "person" {
            Avatar(name: name, key: "p-" + target, size: 32)
        } else {
            Image(systemName: symbol).foregroundStyle(Ink.accentText).accessibilityHidden(true)
        }
    }

    private var symbol: String {
        switch kind {
        case "mine": return "laptopcomputer.and.iphone"
        case "everyone": return "person.3"
        default:
            switch platform.lowercased() {
            case "android", "ios": return "iphone"
            case "windows", "macos", "darwin", "linux": return "laptopcomputer"
            default: return "display"
            }
        }
    }
}

struct TwoLines: View {
    let title: String
    var detail: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(title).foregroundStyle(Ink.label)
            if let detail, !detail.isEmpty { Text(detail).font(.subheadline).foregroundStyle(Ink.muted) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

// A short message after a change, at the bottom of the page.
struct ToastView: View {
    let text: String?

    var body: some View {
        if let text {
            Text(text)
                .font(.subheadline.weight(.medium))
                .foregroundStyle(Ink.label)
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
                .background(Ink.surface)
                .clipShape(Capsule())
                .shadow(radius: 4)
                .padding(.bottom, 16)
        }
    }
}

// MARK: This iPhone

struct ThisPhonePage: View {
    @EnvironmentObject private var mesh: Mesh
    @EnvironmentObject private var sharing: SharingStore
    @State private var choosing = false
    @State private var changing: SharingView.Grant? = nil
    @State private var renaming = false

    private var view: SharingView { sharing.view }
    private var name: String {
        if !view.device.name.isEmpty { return view.device.name }
        return mesh.deviceLabel.isEmpty ? "This iPhone" : mesh.deviceLabel
    }

    var body: some View {
        List {
            Section { IPhoneCard() }
            if view.loaded {
                Section {
                    ForEach(view.grants) { grant in
                        Button { changing = grant } label: {
                            HStack(spacing: 12) {
                                SymbolRow(width: 32, spacing: 12) {
                                    TargetMark(kind: grant.kind, target: grant.target, name: view.name(of: grant, workspace: mesh.workspace))
                                } content: {
                                    TwoLines(title: view.name(of: grant, workspace: mesh.workspace), detail: SharingWords.seeOnly)
                                }
                                Image(systemName: "chevron.right").font(.footnote).foregroundStyle(Ink.muted).accessibilityHidden(true)
                            }
                            .accessibilityElement(children: .combine)
                        }
                    }
                    Button { choosing = true } label: {
                        Label(SharingWords.shareWithSomeone, systemImage: "plus")
                    }
                } header: {
                    Text(SharingWords.whoCanSee).textCase(nil)
                } footer: {
                    if view.alone { Text(SharingWords.alone(mesh.workspace)) }
                }
                if let note = SharingWords.cutOff(problem: sharing.problem, offline: mesh.offline) {
                    Section { Label(note, systemImage: "wifi.exclamationmark").font(.subheadline).foregroundStyle(Ink.muted) }
                }
                Section {
                    Button { renaming = true } label: {
                        LabeledContent("Device name", value: name).foregroundStyle(Ink.label)
                    }
                    if let history = view.history, !history.isEmpty {
                        NavigationLink("History") { HistoryPage(sessions: history, me: mesh.status?.me?.owner_name ?? "") }
                    }
                    LabeledContent("Workspace", value: mesh.workspaceName)
                    LabeledContent("Address", value: mesh.status?.ipv4 ?? "Not connected")
                }
            } else if sharing.refreshing || (sharing.problem == nil && !mesh.offline) {
                // Not asked yet, or being asked.
                Section {
                    ProgressView().frame(maxWidth: .infinity).accessibilityLabel("Loading")
                }
            } else {
                Section {
                    VStack(alignment: .leading, spacing: 12) {
                        Text(mesh.offline ? DeviceWords.offline : sharing.problem ?? SharingWords.cantReach)
                            .font(.headline)
                        Button("Try again") { Task { await sharing.refresh(force: true) } }
                            .buttonStyle(BigButton(primary: false))
                    }
                    .padding(.vertical, 4)
                }
            }
        }
        .scrollContentBackground(.hidden)
        .background(Ink.canvas)
        .navigationTitle(name)
        .navigationBarTitleDisplayMode(.inline)
        .task { await sharing.refresh(force: true) }
        .refreshable { await sharing.refresh(force: true) }
        .overlay(alignment: .bottom) { ToastView(text: sharing.toast) }
        .sheet(isPresented: $choosing) { ShareSheet() }
        .sheet(item: $changing) { grant in
            NavigationStack {
                GrantPage(grant: grant) { changing = nil }
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) { Button("Done") { changing = nil } }
                    }
            }
        }
        .sheet(isPresented: $renaming) { RenameSheet() }
    }
}

// Share with someone: who, then what they can do. On an iPhone that is See.
struct ShareSheet: View {
    @EnvironmentObject private var mesh: Mesh
    @EnvironmentObject private var sharing: SharingStore
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            List {
                Section {
                    Text(SharingWords.whoCanSeeQuestion).foregroundStyle(Ink.muted)
                }
                Section {
                    ForEach(sharing.view.peopleChoices(workspace: mesh.workspace)) { choice in
                        NavigationLink { destination(choice) } label: { row(choice) }
                    }
                } header: {
                    Text("People").textCase(nil)
                }
                if !sharing.view.deviceChoices().isEmpty {
                    Section {
                        ForEach(sharing.view.deviceChoices()) { choice in
                            NavigationLink { destination(choice) } label: { row(choice) }
                        }
                    } header: {
                        Text("One of my devices").textCase(nil)
                    }
                }
            }
            .scrollContentBackground(.hidden)
            .background(Ink.canvas)
            .navigationTitle(SharingWords.shareWithSomeone)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
            }
        }
    }

    private func row(_ choice: SharingView.Choice) -> some View {
        let given = sharing.view.grant(choice.kind, choice.target)
        let platform = sharing.view.devices.first(where: { $0.id == choice.target })?.platform ?? ""
        return SymbolRow(width: 32, spacing: 12) {
            TargetMark(kind: choice.kind, target: choice.target, name: choice.name, platform: platform)
        } content: {
            TwoLines(title: choice.name, detail: given != nil ? SharingWords.seeOnly : choice.kind == "everyone" ? SharingWords.everyoneLater : nil)
        }
        .accessibilityElement(children: .combine)
    }

    @ViewBuilder private func destination(_ choice: SharingView.Choice) -> some View {
        if let grant = sharing.view.grant(choice.kind, choice.target) {
            GrantPage(grant: grant) { dismiss() }
        } else {
            LevelPage(choice: choice) { dismiss() }
        }
    }
}

// See, View, Control, with only See possible on an iPhone.
struct LevelChips: View {
    var body: some View {
        HStack(spacing: 8) {
            ForEach([Access.see, .view, .control], id: \.self) { level in
                Text(level.word)
                    .font(.subheadline.weight(.medium))
                    .frame(maxWidth: .infinity, minHeight: 36)
                    .background(level == .see ? Ink.accent : Ink.fill)
                    .foregroundStyle(level == .see ? Color.white : Ink.muted)
                    .clipShape(RoundedRectangle(cornerRadius: 10))
                    .opacity(level == .see ? 1 : 0.55)
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(SharingWords.levelsSpoken)
    }
}

struct SharingHead: View {
    let kind: String
    let target: String
    let name: String
    let title: String
    let detail: String

    var body: some View {
        SymbolRow(width: 32) {
            TargetMark(kind: kind, target: target, name: name)
        } content: {
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.title3.bold()).accessibilityAddTraits(.isHeader)
                Text(detail).font(.subheadline).foregroundStyle(Ink.muted)
            }
        }
        .padding(.vertical, 4)
    }
}

struct LevelPage: View {
    let choice: SharingView.Choice
    let done: () -> Void
    @EnvironmentObject private var mesh: Mesh
    @EnvironmentObject private var sharing: SharingStore
    @State private var failure: String? = nil

    var body: some View {
        List {
            Section {
                SharingHead(kind: choice.kind, target: choice.target, name: choice.name,
                            title: SharingWords.shareTitle(kind: choice.kind, name: choice.name), detail: "What can they do?")
            }
            Section {
                LevelChips()
                Text(SharingWords.seeLine(kind: choice.kind, name: choice.name))
            } footer: {
                Text(DeviceWords.iPhoneClosed)
            }
            if mesh.offline {
                Section { Text(SharingWords.offlineShare).foregroundStyle(Ink.muted) }
            }
            if let failure {
                Section { Text(failure) }
            }
            Section {
                Button("Share") { share() }
                    .buttonStyle(BigButton())
                    .disabled(mesh.offline || sharing.busy)
            }
            .listRowBackground(Color.clear)
        }
        .scrollContentBackground(.hidden)
        .background(Ink.canvas)
        .navigationTitle(choice.name)
        .navigationBarTitleDisplayMode(.inline)
    }

    // Giving more needs Multies' answer first.
    private func share() {
        Task {
            if let problem = await sharing.setGrant(kind: choice.kind, target: choice.target, level: "see") {
                failure = problem
                UIAccessibility.post(notification: .announcement, argument: problem)
            } else {
                sharing.say("Shared")
                done()
            }
        }
    }
}

struct GrantPage: View {
    let grant: SharingView.Grant
    let done: () -> Void
    @EnvironmentObject private var mesh: Mesh
    @EnvironmentObject private var sharing: SharingStore
    @State private var failure: String? = nil

    private var name: String { sharing.view.name(of: grant, workspace: mesh.workspace) }

    var body: some View {
        List {
            Section {
                SharingHead(kind: grant.kind, target: grant.target, name: name, title: name, detail: SharingWords.grantSubtitle(kind: grant.kind))
            }
            Section {
                LevelChips()
                Text(SharingWords.seeLine(kind: grant.kind, name: name))
            } footer: {
                Text(DeviceWords.iPhoneClosed)
            }
            if let failure {
                Section { Text(failure) }
            }
            // Taking it away counts here at once, offline too.
            Section {
                Button(SharingWords.stopTitle(kind: grant.kind, name: name)) { stop() }
                    .buttonStyle(BigButton(danger: true))
                    .disabled(sharing.busy)
            }
            .listRowBackground(Color.clear)
        }
        .scrollContentBackground(.hidden)
        .background(Ink.canvas)
        .navigationTitle(name)
        .navigationBarTitleDisplayMode(.inline)
    }

    private func stop() {
        Task {
            if let problem = await sharing.setGrant(kind: grant.kind, target: grant.target, level: "none") {
                failure = problem
                UIAccessibility.post(notification: .announcement, argument: problem)
            } else {
                sharing.say("No longer shared")
                done()
            }
        }
    }
}

struct RenameSheet: View {
    @EnvironmentObject private var mesh: Mesh
    @EnvironmentObject private var sharing: SharingStore
    @Environment(\.dismiss) private var dismiss
    @State private var name = ""
    @State private var failure: String? = nil

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Name people see", text: $name)
                        .textInputAutocapitalization(.words)
                        .submitLabel(.done)
                        .onSubmit(save)
                } header: {
                    Text("Name people see").textCase(nil)
                } footer: {
                    if let failure { Text(failure) }
                }
            }
            .navigationTitle("Device name")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Save", action: save).disabled(sharing.busy || SharingWords.cleanName(name) == nil)
                }
            }
            .onAppear {
                name = !sharing.view.device.name.isEmpty ? sharing.view.device.name : mesh.deviceLabel
            }
        }
        .presentationDetents([.medium, .large])
    }

    private func save() {
        guard let clean = SharingWords.cleanName(name) else {
            failure = "Enter a name for this device."
            return
        }
        Task {
            if let problem = await sharing.rename(clean) {
                failure = problem
                UIAccessibility.post(notification: .announcement, argument: problem)
            } else {
                mesh.renamed(clean)
                dismiss()
            }
        }
    }
}

// MARK: One of my other devices

// What it allows this iPhone. It is changed on that device, or in Multies.
struct OwnDevicePage: View {
    let device: TeamDevice
    @EnvironmentObject private var mesh: Mesh

    init(device: TeamDevice) {
        self.device = device
    }

    var body: some View {
        List {
            if device.isIPhone {
                Section {
                    IPhoneCard(text: DeviceWords.unattended(device))
                } footer: {
                    Text("To change who can see it, use that iPhone, or Multies on a computer.")
                }
            } else {
                Section {
                    SymbolRow(width: 32, spacing: 12) {
                        Image(systemName: "iphone").foregroundStyle(Ink.accentText).accessibilityHidden(true)
                    } content: {
                        TwoLines(title: mesh.deviceLabel.isEmpty ? "This iPhone" : mesh.deviceLabel, detail: DeviceWords.allows(device))
                    }
                    .accessibilityElement(children: .combine)
                } header: {
                    Text("What it allows this iPhone").textCase(nil)
                }
                Section {
                    TwoLines(title: "Always allow", detail: DeviceWords.alwaysSummary(device))
                        .accessibilityElement(children: .combine)
                } header: {
                    Text("When nobody is there").textCase(nil)
                } footer: {
                    Text(DeviceWords.changeIt(device))
                }
            }
            Section {
                LabeledContent("Type", value: device.kind)
                LabeledContent("Status", value: device.seenNow)
                if !device.address.isEmpty { LabeledContent("Address", value: device.address) }
            } header: {
                Text("Details").textCase(nil)
            }
        }
        .scrollContentBackground(.hidden)
        .background(Ink.canvas)
        .navigationTitle(device.label)
        .navigationBarTitleDisplayMode(.inline)
    }
}

// MARK: Notices

struct NoticeCard: View {
    let notice: SharingView.Notice
    @EnvironmentObject private var mesh: Mesh
    @EnvironmentObject private var sharing: SharingStore
    @State private var removing = false
    @State private var failure: String? = nil

    init(notice: SharingView.Notice) {
        self.notice = notice
    }

    private var me: String { mesh.status?.me?.owner_name ?? "" }
    private var now: Int64 { Int64(Date().timeIntervalSince1970 * 1000) }

    private var opened: SharingView.Session? {
        if case .opened(let session, _) = notice { return session }
        return nil
    }

    private var joined: (id: String, name: String)? {
        if case .joined(let id, let name, _) = notice { return (id, name) }
        return nil
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(alignment: .top, spacing: 12) {
                SymbolRow(width: 36, spacing: 12, alignment: .top) {
                    mark
                } content: {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(SharingWords.noticeTitle(notice, me: me)).font(.headline)
                        Text(SharingWords.noticeText(notice, now: now, zone: .current)).font(.subheadline).foregroundStyle(Ink.muted)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .accessibilityElement(children: .combine)
                }
                if let session = opened {
                    Button { seen(sessions: [session.id], joins: []) } label: {
                        Image(systemName: "xmark").font(.footnote.weight(.semibold)).foregroundStyle(Ink.muted)
                            .frame(minWidth: 44, minHeight: 44)
                    }
                    .buttonStyle(.borderless)
                    .accessibilityLabel("Dismiss")
                    .disabled(sharing.busy)
                }
            }
            if let device = joined {
                // Side by side when they fit, one above the other at large text sizes.
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 10) { answers(device.id) }
                    VStack(spacing: 10) { answers(device.id) }
                }
                .disabled(sharing.busy)
            }
            if let failure { Text(failure).font(.footnote).foregroundStyle(Ink.muted) }
        }
        .padding(.vertical, 6)
        .sheet(isPresented: $removing) {
            if let device = joined { RemoveSheet(id: device.id, name: device.name) }
        }
    }

    @ViewBuilder private func answers(_ id: String) -> some View {
        Button(SharingWords.wasMe) { seen(sessions: [], joins: [id]) }
            .buttonStyle(BigButton(primary: false))
        Button(SharingWords.notMe) { removing = true }
            .buttonStyle(BigButton(danger: true))
    }

    @ViewBuilder private var mark: some View {
        if let session = opened {
            let who = SharingWords.viewer(session, me: me)
            Avatar(name: who, key: "p-" + who, size: 36)
        } else {
            Image(systemName: "iphone").font(.title3).frame(width: 36).foregroundStyle(Ink.accentText).accessibilityHidden(true)
        }
    }

    private func seen(sessions: [String], joins: [String]) {
        Task {
            failure = await sharing.markSeen(sessions: sessions, joins: joins)
            if let failure { UIAccessibility.post(notification: .announcement, argument: failure) }
        }
    }
}

// "It wasn't me": the new device leaves the account.
struct RemoveSheet: View {
    let id: String
    let name: String
    @EnvironmentObject private var mesh: Mesh
    @EnvironmentObject private var sharing: SharingStore
    @Environment(\.dismiss) private var dismiss
    @State private var failure: String? = nil

    init(id: String, name: String) {
        self.id = id
        self.name = name
    }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                Text(SharingWords.removeTitle(name)).font(.title2.bold()).accessibilityAddTraits(.isHeader)
                Text(SharingWords.removeText)
                if mesh.offline { Text(SharingWords.offlineRemove).foregroundStyle(Ink.muted) }
                if let failure { Text(failure).foregroundStyle(Ink.muted) }
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 10) { choices }
                    VStack(spacing: 10) { choices }
                }
            }
            .padding(24)
        }
        .foregroundStyle(Ink.label)
        .background(Ink.canvas)
        .presentationDetents([.medium, .large])
    }

    @ViewBuilder private var choices: some View {
        Button("Cancel") { dismiss() }.buttonStyle(BigButton(primary: false))
        Button("Remove") { remove() }
            .buttonStyle(BigButton(danger: true))
            .disabled(mesh.offline || sharing.busy)
    }

    private func remove() {
        Task {
            if let problem = await sharing.removeDevice(id) {
                failure = problem
                UIAccessibility.post(notification: .announcement, argument: problem)
            } else {
                sharing.say("Removed from your account")
                dismiss()
            }
        }
    }
}

// MARK: History

// Who used this iPhone, newest first. Nobody can open an iPhone, so this is
// shown only when there is something in it.
struct HistoryPage: View {
    let sessions: [SharingView.Session]
    let me: String

    private var days: [String] {
        var out: [String] = []
        for s in sessions {
            let day = SharingWords.dayText(s.startedMS, now: now, zone: .current)
            if !out.contains(day) { out.append(day) }
        }
        return out
    }
    private var now: Int64 { Int64(Date().timeIntervalSince1970 * 1000) }

    var body: some View {
        List {
            ForEach(days, id: \.self) { day in
                Section {
                    ForEach(sessions.filter { SharingWords.dayText($0.startedMS, now: now, zone: .current) == day }) { s in
                        HStack(alignment: .top, spacing: 12) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(SharingWords.viewer(s, me: me))
                                Text(SharingWords.historyLine(s)).font(.subheadline).foregroundStyle(Ink.muted)
                                if s.unattended {
                                    Label(SharingWords.openedWithoutAsking, systemImage: "lock").font(.footnote).foregroundStyle(Ink.muted)
                                }
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            Text(SharingWords.clock(s.startedMS, zone: .current)).font(.subheadline).foregroundStyle(Ink.muted)
                        }
                        .accessibilityElement(children: .combine)
                    }
                } header: {
                    Text(day.prefix(1).uppercased() + String(day.dropFirst())).textCase(nil)
                }
            }
        }
        .scrollContentBackground(.hidden)
        .background(Ink.canvas)
        .navigationTitle("History")
        .navigationBarTitleDisplayMode(.inline)
    }
}
