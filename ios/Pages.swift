import SwiftUI
import UIKit

struct RootView: View {
    @EnvironmentObject private var mesh: Mesh
    @EnvironmentObject private var sharing: SharingStore
    @State private var name = ""

    var body: some View {
        Group {
            if !mesh.joined {
                WelcomePage()
            } else if mesh.needsExplanation {
                ExplainPage()
            } else {
                home
            }
        }
        .foregroundStyle(Ink.label)
        .modifier(PictureReady())
        // A link from outside joins nothing until the person agrees.
        .alert("Add this iPhone to a Multies workspace?", isPresented: asking($mesh.pendingAdd), presenting: mesh.pendingAdd) { link in
            TextField("Name of this iPhone", text: $name)
            Button("Add") { mesh.add(link, name: name) }
            Button("Not now", role: .cancel) {}
        } message: { _ in
            Text("Your team will see this name. Only continue if you opened this from Multies yourself.")
        }
        .alert("Join \(mesh.pendingInvite?.network ?? "this network")?", isPresented: asking($mesh.pendingInvite), presenting: mesh.pendingInvite) { invite in
            Button("Join") { mesh.join(invite) }
            Button("Not now", role: .cancel) {}
        } message: { invite in
            Text("This adds this iPhone to \(invite.network) on \(invite.host). Only continue if someone you trust sent you this link.")
        }
        .onChange(of: mesh.pendingAdd) { link in
            if link != nil { name = mesh.suggestedName }
        }
        // Signing out removed what this iPhone kept about its sharing.
        .onChange(of: mesh.joined) { joined in
            if !joined { sharing.forget() }
        }
    }

#if DEBUG
    // A picture of one page or state, in a simulator (Pictures.swift).
    @ViewBuilder private var home: some View {
        if let page = Pictures.page { PictureScreen(page: page) } else { HomePage() }
    }
#else
    private var home: some View { HomePage() }
#endif

    private func asking<T>(_ value: Binding<T?>) -> Binding<Bool> {
        Binding(get: { value.wrappedValue != nil }, set: { if !$0 { value.wrappedValue = nil } })
    }
}

// One sentence about what happened, read out when it appears.
private struct NoteView: View {
    let text: String

    var body: some View {
        Label(text, systemImage: "info.circle")
            .font(.subheadline)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(14)
            .background(Ink.surface)
            .clipShape(RoundedRectangle(cornerRadius: 14))
            .onAppear { UIAccessibility.post(notification: .announcement, argument: text) }
    }
}

private struct WelcomePage: View {
    @EnvironmentObject private var mesh: Mesh
    @State private var inviting = false
    @State private var invite = ""

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                BrandMark().frame(width: 56, height: 56).padding(.top, 48)
                Text("Your team's devices, one tap away").font(.largeTitle.bold()).accessibilityAddTraits(.isHeader)
                Text("See your team's computers and phones, and view a screen when its owner says yes.")
                    .font(.title3).foregroundStyle(Ink.muted)
                VStack(alignment: .leading, spacing: 6) {
                    Text("Have a QR code?").font(.headline)
                    Text("In Multies on a computer, open Devices, then Add a device. Scan the code with the Camera app.")
                        .font(.subheadline).foregroundStyle(Ink.muted)
                }
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Ink.surface)
                .clipShape(RoundedRectangle(cornerRadius: 16))
            }
            .padding(24)
        }
        .background(Ink.canvas)
        .safeAreaInset(edge: .bottom) { actions }
        .alert("Join with an invite link", isPresented: $inviting) {
            // The link holds a one-time key, so it is entered hidden.
            SecureField("Paste the link", text: $invite)
            Button("Continue") {
                let link = invite
                invite = ""
                // The next question needs this one to have closed.
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.4) { mesh.open(link) }
            }
            Button("Cancel", role: .cancel) { invite = "" }
        } message: {
            Text("Paste the link an admin sent you.")
        }
    }

    private var actions: some View {
        VStack(spacing: 12) {
            if let note = mesh.note { NoteView(text: note) }
            Button { mesh.signIn() } label: {
                HStack(spacing: 10) {
                    if mesh.busy { ProgressView().tint(.white) }
                    Text(mesh.busy ? "Connecting…" : "Continue with Multies")
                }
            }
            .buttonStyle(BigButton())
            .disabled(mesh.busy)
            if mesh.joining != nil {
                Text("An administrator may need to approve this iPhone.").font(.footnote).foregroundStyle(Ink.muted)
                Button("Cancel") { mesh.cancelJoin() }.frame(minHeight: 44)
            } else {
                Button("Have an invite link?") { inviting = true }.frame(minHeight: 44).disabled(mesh.busy)
            }
        }
        .padding(.horizontal, 24)
        .padding(.vertical, 12)
        .background(Ink.canvas)
    }
}

private struct ExplainPage: View {
    @EnvironmentObject private var mesh: Mesh

    private let facts = [
        "Only traffic for your team's devices goes through Mnet, encrypted. The rest of your internet is left alone, and nothing is used for advertising.",
        "The Mnet service and your team's devices receive this phone's identity and connection details, including its address on your Wi-Fi, so they can reach it safely.",
        "To find a direct route, Google and Cloudflare see where this phone connects from.",
    ]

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 18) {
                Image(systemName: "lock.shield").font(.system(size: 48)).foregroundStyle(Ink.accentText)
                    .padding(.top, 48).accessibilityHidden(true)
                Text("One question from your iPhone").font(.largeTitle.bold()).accessibilityAddTraits(.isHeader)
                Text("Your iPhone will ask to add a VPN configuration. That is how Mnet reaches your team's devices. Nothing else on your phone changes.")
                    .font(.title3)
                ForEach(facts, id: \.self) { fact in
                    Label(fact, systemImage: "checkmark").font(.subheadline).foregroundStyle(Ink.muted)
                }
            }
            .padding(24)
        }
        .background(Ink.canvas)
        .safeAreaInset(edge: .bottom) {
            VStack(spacing: 12) {
                if let note = mesh.note { NoteView(text: note) }
                Button("Continue") { mesh.explained() }.buttonStyle(BigButton()).disabled(mesh.busy)
            }
            .padding(24)
            .background(Ink.canvas)
        }
    }
}

struct HomePage: View {
    @EnvironmentObject private var mesh: Mesh
    @EnvironmentObject private var sharing: SharingStore
    @StateObject private var updates = Updates()
    @Environment(\.scenePhase) private var phase
    @State private var query = ""
    @State private var picked: TeamDevice? = nil
    @State private var viewing: TeamDevice? = nil
    // Asked for from the device card: opened once the card has closed, as iOS
    // presents nothing over a page that is still going away.
    @State private var viewNext: TeamDevice? = nil
    @State private var settings = false

    private var devices: [TeamDevice] { TeamList.devices(mesh.status) }
    private var groups: [TeamGroup] {
        TeamList.groups(devices, selfOwner: mesh.status?.me?.owner_id ?? "", query: query)
    }
    private var canConnect: Bool {
        mesh.switchedOff || mesh.vpn == .invalid || (mesh.vpn == .disconnected && !mesh.offline)
    }
    // This iPhone has a page of its own in a Multies workspace.
    private var hasPage: Bool { mesh.isWorkspace || sharing.view.loaded }

    var body: some View {
        NavigationStack {
            list
                .scrollContentBackground(.hidden)
                .background(Ink.canvas)
                .navigationTitle("Mnet")
                .toolbar {
                    Button { settings = true } label: { Image(systemName: "gearshape") }.accessibilityLabel("Settings")
                }
                .refreshable {
                    await mesh.refresh()
                    if mesh.joined { await sharing.refresh(force: true) }
                }
                .task { if mesh.joined { await sharing.refresh(force: false) } }
                .task(id: phase) { if phase == .active { await updates.check() } }
                .overlay(alignment: .bottom) { ToastView(text: sharing.toast) }
        }
        .sheet(isPresented: $settings) { SettingsPage() }
        .sheet(item: $picked, onDismiss: {
            guard let next = viewNext else { return }
            viewNext = nil
            viewing = next
        }) { device in
            DeviceSheet(device: device, mine: mesh.isMine(device)) { viewNext = device }
        }
        .fullScreenCover(item: $viewing) { ViewerPage(device: $0) }
    }

    @ViewBuilder private var list: some View {
        if devices.count > TeamList.searchAbove {
            rows.searchable(text: $query, prompt: "Find a device or person")
        } else {
            rows
        }
    }

    private var rows: some View {
        List {
            Section { connection }
            if query.isEmpty, let update = updates.card {
                Section { UpdateCard(offer: update) { updates.close() } }
            }
            if query.isEmpty && !mesh.removed {
                ForEach(sharing.view.notices) { notice in
                    Section { NoticeCard(notice: notice) }
                }
            }
            ForEach(groups) { group in
                Section {
                    if group.mine && query.isEmpty { thisPhone }
                    ForEach(group.devices) { device in
                        Button { picked = device } label: { DeviceRow(device: device, mine: group.mine) }
                    }
                    if group.mine && query.isEmpty && mesh.connected && group.devices.isEmpty {
                        VStack(alignment: .leading, spacing: 6) {
                            Text("Only this phone so far.").font(.headline)
                            Text("To add another, open Multies on a computer, then Devices, then Add a device.")
                                .font(.subheadline).foregroundStyle(Ink.muted)
                        }
                    }
                } header: {
                    header(group, first: group.id == firstShared)
                }
            }
            if query.isEmpty && mesh.connected && mesh.isWorkspace && !groups.contains(where: { !$0.mine }) {
                Section {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Nothing shared with you yet.").font(.headline)
                        Text("When someone shares a device, it appears here.").font(.subheadline).foregroundStyle(Ink.muted)
                    }
                    .accessibilityElement(children: .combine)
                } header: {
                    Text("Shared with me").textCase(nil).accessibilityAddTraits(.isHeader)
                }
            }
        }
    }

    // "Shared with me" heads the first group of someone else's devices.
    private var firstShared: String? {
        guard mesh.isWorkspace else { return nil }
        return groups.first(where: { !$0.mine && $0.id.hasPrefix("p-") })?.id
    }

    // "My devices" and "Shared with me" are the same kind of heading, in the
    // list's own heading style. A person under "Shared with me" is one step
    // smaller, with how many devices in the quiet colour.
    @ViewBuilder private func header(_ group: TeamGroup, first: Bool) -> some View {
        if group.id.hasPrefix("p-") {
            VStack(alignment: .leading, spacing: 12) {
                if first { Text("Shared with me").accessibilityAddTraits(.isHeader) }
                HStack(spacing: 8) {
                    Avatar(name: group.title, key: group.id, size: 22)
                    Text(group.title).font(.subheadline.weight(.semibold)).foregroundStyle(Ink.label)
                    Spacer()
                    Text(group.devices.count == 1 ? "1 device" : "\(group.devices.count) devices")
                        .font(.footnote).foregroundStyle(Ink.muted)
                }
                .accessibilityElement(children: .combine)
            }
            .textCase(nil)
        } else {
            Text(group.title).textCase(nil).accessibilityAddTraits(.isHeader)
        }
    }

    @ViewBuilder private var connection: some View {
        HStack(spacing: 10) {
            Circle().fill(mesh.connected && !mesh.offline ? Ink.success : Color.gray).frame(width: 10, height: 10)
            VStack(alignment: .leading, spacing: 2) {
                Text(mesh.headline).font(.headline)
                if let hint = mesh.hint { Text(hint).font(.subheadline).foregroundStyle(Ink.muted) }
            }
        }
        .accessibilityElement(children: .combine)
        if mesh.removed {
            Button("Join again") { mesh.signOut() }.disabled(mesh.busy)
        } else if canConnect {
            Button(mesh.switchedOff ? "Turn on Mnet" : "Connect") { mesh.turnOn() }.disabled(mesh.busy)
        }
        if let note = mesh.note { Text(note).font(.subheadline).foregroundStyle(Ink.muted) }
    }

    @ViewBuilder private var thisPhone: some View {
        if hasPage && !mesh.removed {
            NavigationLink { ThisPhonePage() } label: { thisPhoneRow }
        } else {
            thisPhoneRow
        }
    }

    private var thisPhoneRow: some View {
        SymbolRow {
            Image(systemName: "iphone").foregroundStyle(Ink.accentText).accessibilityHidden(true)
        } content: {
            VStack(alignment: .leading, spacing: 2) {
                Text(mesh.deviceLabel.isEmpty ? "This iPhone" : mesh.deviceLabel)
                Text(mesh.connected ? "This phone" : "This phone · not connected").font(.subheadline).foregroundStyle(Ink.muted)
            }
        }
        .accessibilityElement(children: .combine)
    }
}

private struct DeviceRow: View {
    let device: TeamDevice
    let mine: Bool

    var body: some View {
        HStack(spacing: 14) {
            SymbolRow {
                Image(systemName: device.symbol)
                    .foregroundStyle(device.isOnline ? Ink.accentText : Ink.muted).accessibilityHidden(true)
            } content: {
                VStack(alignment: .leading, spacing: 2) {
                    Text(device.label).foregroundStyle(device.isOnline ? Ink.label : Ink.muted)
                    Text(device.subtitle(mine: mine, now: Int64(Date().timeIntervalSince1970 * 1000)))
                        .font(.subheadline).foregroundStyle(device.isOnline ? Ink.success : Ink.muted)
                }
            }
            Spacer()
            Image(systemName: "chevron.right").font(.footnote).foregroundStyle(Ink.muted).accessibilityHidden(true)
        }
        .frame(minHeight: 44)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }
}

struct DeviceSheet: View {
    let device: TeamDevice
    let mine: Bool
    let view: () -> Void
    @EnvironmentObject private var mesh: Mesh
    @Environment(\.dismiss) private var dismiss
    @State private var copied = false

    init(device: TeamDevice, mine: Bool, view: @escaping () -> Void) {
        self.device = device
        self.mine = mine
        self.view = view
    }

    private var now: Int64 { Int64(Date().timeIntervalSince1970 * 1000) }
    private var route: String {
        if !device.isOnline { return "none" }
        return device.relay == true ? "through the Mnet relay" : "direct"
    }

    var body: some View {
        NavigationStack {
            ScrollView {
                content.padding(24)
            }
            .foregroundStyle(Ink.label)
            .background(Ink.canvas)
            .navigationBarTitleDisplayMode(.inline)
        }
        .presentationDetents([.medium, .large])
    }

    private var content: some View {
        let advice = DeviceWords.advice(device, mine: mine, connected: mesh.connected && !mesh.offline)
        return VStack(alignment: .leading, spacing: 16) {
            Text(device.label).font(.title2.bold()).accessibilityAddTraits(.isHeader)
            Text(DeviceWords.summary(device, mine: mine, now: now) + (device.openNetwork ? " · " + device.kind : ""))
                .foregroundStyle(Ink.muted)
            if advice.showButton {
                Button("View screen") {
                    // The viewer opens once this card has closed.
                    view()
                    dismiss()
                }
                .buttonStyle(BigButton())
                .disabled(!advice.canView)
            }
            if let hint = advice.hint { Text(hint).font(.subheadline).foregroundStyle(Ink.muted) }
            if mine && !device.openNetwork {
                NavigationLink { OwnDevicePage(device: device) } label: {
                    HStack {
                        Label("Who can use this \(device.noun)", systemImage: "person.2")
                        Spacer()
                        Image(systemName: "chevron.right").font(.footnote).foregroundStyle(Ink.muted).accessibilityHidden(true)
                    }
                    .frame(minHeight: 44)
                    .contentShape(Rectangle())
                }
            }
            if !device.address.isEmpty {
                Button(copied ? "Copied" : "Copy address") {
                    UIPasteboard.general.string = device.address
                    copied = true
                }
                .buttonStyle(BigButton(primary: false))
            }
            DisclosureGroup("Details") {
                VStack(alignment: .leading, spacing: 6) {
                    Text("Type: \(device.kind)")
                    if !device.address.isEmpty {
                        Text("Address: \(device.address)")
                        Text("Name on the network: \(device.name)")
                        Text("Connection: \(route)")
                    }
                }
                .font(.subheadline)
                .foregroundStyle(Ink.muted)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.top, 8)
            }
        }
    }
}

private struct SettingsPage: View {
    @EnvironmentObject private var mesh: Mesh
    @Environment(\.dismiss) private var dismiss
    @State private var leaving = false
    @State private var renaming = false

    private var version: String { Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "" }
    private var power: Binding<Bool> {
        Binding(get: { !mesh.switchedOff }, set: { on in if on { mesh.turnOn() } else { mesh.turnOff() } })
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    if mesh.isWorkspace && !mesh.removed {
                        Button { renaming = true } label: {
                            LabeledContent("Device name", value: mesh.deviceLabel.isEmpty ? "iPhone" : mesh.deviceLabel).foregroundStyle(Ink.label)
                        }
                    } else {
                        LabeledContent("This iPhone", value: mesh.deviceLabel.isEmpty ? "iPhone" : mesh.deviceLabel)
                    }
                    LabeledContent("Workspace", value: mesh.workspaceName)
                    Toggle("Mnet", isOn: power).disabled(mesh.busy || mesh.removed)
                } footer: {
                    Text(mesh.switchedOff ? "Mnet is off. Turn it on to reach your team's devices." : "On. Reconnects by itself.")
                }
                Section {
                    LabeledContent("Address", value: mesh.status?.ipv4 ?? "Not connected")
                    LabeledContent("Version", value: version)
                } header: {
                    Text("Technical details")
                } footer: {
                    Text("You can view other devices from this iPhone. Showing this iPhone's own screen to others is not available yet.")
                }
                Section("Privacy and support") {
                    Link("Privacy policy", destination: URL(string: "https://multies.si/mnet/privacy")!)
                    Link("Email support", destination: URL(string: "mailto:contact@fintex.au")!)
                    Text("Mnet is operated by Fintex Australia Pty Ltd. Never email passwords or keys.")
                        .font(.footnote).foregroundStyle(Ink.muted)
                }
                Section {
                    Button(mesh.busy ? "Please wait…" : "Sign out", role: .destructive) { leaving = true }.disabled(mesh.busy)
                    if let note = mesh.note { Text(note).font(.subheadline) }
                }
            }
            .navigationTitle("Settings")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { Button("Done") { dismiss() } }
            .alert("Sign out?", isPresented: $leaving) {
                Button("Sign out", role: .destructive) { mesh.signOut() }
                Button("Cancel", role: .cancel) {}
            } message: {
                Text("This iPhone will be removed from \(mesh.workspaceName). To come back, join again.")
            }
            .onChange(of: mesh.joined) { joined in
                if !joined { dismiss() }
            }
            .sheet(isPresented: $renaming) { RenameSheet() }
        }
    }
}
