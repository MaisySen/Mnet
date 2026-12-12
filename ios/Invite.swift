import Foundation

// The one link a person needs to add this device to a network, in the two
// forms the control plane hands out:
//
//   https://HOST[:PORT]/invite#n=NETWORK&k=KEY
//   mnet://invite?s=ORIGIN&n=NETWORK&k=KEY
//
// The same rules as the Go reader (internal/invite/invite.go) and the Android
// one (Invite.java), with the same test cases. Reading a link joins nothing
// and saves nothing: the app asks the person first. The text is read as
// UTF-16 units, so nothing here depends on how a platform parses a URL.
struct MnetInvite: Equatable {
    // What the person is told about anything that is not a usable invite.
    static let refusal = "That is not a Mnet invite link. Ask whoever invited you to send it again."

    // The control server, as scheme://host[:port] in lowercase.
    let server: String
    let network: String
    // The one-time key. Never shown and never logged.
    let key: String

    // The server without its scheme, for the person to recognise.
    var host: String {
        guard let range = server.range(of: "://") else { return server }
        return String(server[range.upperBound...])
    }

    private typealias Units = [UInt16]
    // A real invite is far shorter. Nothing longer is read at all.
    private static let maxLink = 512

    private static func units(_ string: String) -> Units { return Array(string.utf16) }
    private static func text(_ units: Units) -> String { return String(decoding: units, as: UTF16.self) }
    private static func unit(_ character: Character) -> UInt16 { return String(character).utf16.first ?? 0 }

    static func parse(_ link: String) -> MnetInvite? {
        let all = trim(units(link))
        if all.isEmpty || text(all).utf8.count > maxLink { return nil }
        let hash = all.firstIndex(of: unit("#"))
        var fragment: Units? = nil
        var rest = all
        if let hash = hash {
            fragment = Array(all[(hash + 1)...])
            rest = Array(all[..<hash])
        }
        if rest.contains(where: { $0 < 0x20 || $0 == 0x7f }) { return nil }
        guard let colon = rest.firstIndex(of: unit(":")), colon > 0 else { return nil }
        let scheme = text(lower(Array(rest[..<colon])))
        rest = Array(rest[(colon + 1)...])
        // A lone trailing question mark asks nothing.
        if let first = rest.firstIndex(of: unit("?")), first == rest.count - 1 { rest.removeLast() }
        var query: Units? = nil
        if let question = rest.firstIndex(of: unit("?")) {
            query = Array(rest[(question + 1)...])
            rest = Array(rest[..<question])
        }
        guard rest.count >= 2, rest[0] == unit("/"), rest[1] == unit("/") else { return nil }
        let afterSlashes = Array(rest[2...])
        var authority = afterSlashes
        var path: Units = []
        if let slash = afterSlashes.firstIndex(of: unit("/")) {
            authority = Array(afterSlashes[..<slash])
            path = Array(afterSlashes[slash...])
        }

        var server: String? = nil
        var values: [Units?]? = nil
        if scheme == "mnet" {
            if text(authority) != "invite" || path.contains(where: { $0 != unit("/") }) { return nil }
            if let fragment = fragment, !fragment.isEmpty { return nil }
            guard let query = query else { return nil }
            values = named(query, needServer: true)
            if let found = values, let written = found[0] { server = origin(written) }
        } else if scheme == "https" || scheme == "http" {
            if text(path) != "/invite" || query != nil { return nil }
            guard let fragment = fragment else { return nil }
            values = named(fragment, needServer: false)
            server = origin(scheme: scheme, authority: authority)
        } else {
            return nil
        }
        guard let found = values, let address = server, let network = found[1], let key = found[2] else { return nil }
        if !isNetwork(network) || !isKey(key) { return nil }
        return MnetInvite(server: address, network: text(network), key: text(key))
    }

    // The whitespace Go's strings.TrimSpace removes.
    private static func isSpace(_ c: UInt16) -> Bool {
        return c == 0x20 || (c >= 0x09 && c <= 0x0d) || c == 0x85 || c == 0xa0 || c == 0x1680
            || (c >= 0x2000 && c <= 0x200a) || c == 0x2028 || c == 0x2029 || c == 0x202f || c == 0x205f || c == 0x3000
    }

    private static func trim(_ s: Units) -> Units {
        var start = 0
        var end = s.count
        while start < end && isSpace(s[start]) { start += 1 }
        while end > start && isSpace(s[end - 1]) { end -= 1 }
        return Array(s[start..<end])
    }

    // Only ASCII letters are folded. A letter from another alphabet stays as
    // it is and is then refused by the host rule.
    private static func lower(_ s: Units) -> Units {
        return s.map { $0 >= 0x41 && $0 <= 0x5a ? $0 + 0x20 : $0 }
    }

    private static func isDigit(_ c: UInt16) -> Bool { return c >= 0x30 && c <= 0x39 }
    private static func isLowerLetter(_ c: UInt16) -> Bool { return c >= 0x61 && c <= 0x7a }
    private static func isUpperLetter(_ c: UInt16) -> Bool { return c >= 0x41 && c <= 0x5a }
    private static func isNameUnit(_ c: UInt16) -> Bool { return isDigit(c) || isLowerLetter(c) }

    // [a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?
    private static func isNetwork(_ s: Units) -> Bool {
        guard let first = s.first, let last = s.last, s.count <= 32 else { return false }
        if !isNameUnit(first) || !isNameUnit(last) { return false }
        return !s.contains(where: { !isNameUnit($0) && $0 != unit("-") })
    }

    // mnet_[A-Za-z0-9_-]{16,128}
    private static func isKey(_ s: Units) -> Bool {
        let prefix = units("mnet_")
        guard s.count >= prefix.count + 16, s.count <= prefix.count + 128, Array(s[..<prefix.count]) == prefix else { return false }
        return !s[prefix.count...].contains(where: {
            !isDigit($0) && !isLowerLetter($0) && !isUpperLetter($0) && $0 != unit("_") && $0 != unit("-")
        })
    }

    // The host is shown to the person as the thing to trust, so it is plain
    // ASCII: a name, an IPv4 address or an IPv6 address in brackets.
    // [a-z0-9]([a-z0-9._-]*[a-z0-9.])?  or  \[[0-9a-f:.]*:[0-9a-f:.]*\]
    private static func isHost(_ s: Units) -> Bool {
        guard let first = s.first, let last = s.last else { return false }
        if first == unit("[") {
            guard last == unit("]"), s.count >= 3 else { return false }
            let inner = s[1..<(s.count - 1)]
            let allowed = inner.allSatisfy { isDigit($0) || ($0 >= 0x61 && $0 <= 0x66) || $0 == unit(":") || $0 == unit(".") }
            return allowed && inner.contains(unit(":"))
        }
        if !isNameUnit(first) { return false }
        if s.count > 1 && !isNameUnit(last) && last != unit(".") { return false }
        return s.allSatisfy { isNameUnit($0) || $0 == unit(".") || $0 == unit("_") || $0 == unit("-") }
    }

    // 127(\.(0|[1-9][0-9]{0,2})){3}, with every part at most 255.
    private static func isLoopbackV4(_ s: Units) -> Bool {
        let parts = s.split(separator: unit("."), omittingEmptySubsequences: false).map { Array($0) }
        guard parts.count == 4, text(parts[0]) == "127" else { return false }
        for part in parts[1...] {
            guard let first = part.first, part.count <= 3, part.allSatisfy(isDigit) else { return false }
            if first == unit("0") && part.count > 1 { return false }
            guard let value = Int(text(part)), value <= 255 else { return false }
        }
        return true
    }

    // The values of s, n and k, each given exactly once. Other names are ignored.
    private static func named(_ query: Units, needServer: Bool) -> [Units?]? {
        var found: [Units?] = [nil, nil, nil]
        for pair in query.split(separator: unit("&"), omittingEmptySubsequences: true).map({ Array($0) }) {
            if pair.contains(unit(";")) { return nil }
            var rawName = pair
            var rawValue: Units = []
            if let equals = pair.firstIndex(of: unit("=")) {
                rawName = Array(pair[..<equals])
                rawValue = Array(pair[(equals + 1)...])
            }
            guard let name = unescape(rawName), let value = unescape(rawValue) else { return nil }
            let which: Int
            switch text(name) {
            case "s": which = 0
            case "n": which = 1
            case "k": which = 2
            default: continue
            }
            if found[which] != nil { return nil }
            found[which] = value
        }
        if found[1] == nil || found[2] == nil || (needServer && found[0] == nil) { return nil }
        return found
    }

    private static func hex(_ c: UInt16) -> UInt16? {
        if isDigit(c) { return c - 0x30 }
        if c >= 0x61 && c <= 0x66 { return c - 0x61 + 10 }
        if c >= 0x41 && c <= 0x46 { return c - 0x41 + 10 }
        return nil
    }

    // Query form: %XX is one byte and + is a space. A byte outside ASCII
    // becomes a character no rule here accepts.
    private static func unescape(_ s: Units) -> Units? {
        var out: Units = []
        var i = 0
        while i < s.count {
            let c = s[i]
            if c == unit("%") {
                guard i + 2 < s.count, let high = hex(s[i + 1]), let low = hex(s[i + 2]) else { return nil }
                out.append(high * 16 + low)
                i += 3
            } else {
                out.append(c == unit("+") ? 0x20 : c)
                i += 1
            }
        }
        return out
    }

    // scheme://host[:port] for a server written out in full, as the app link carries it.
    private static func origin(_ url: Units) -> String? {
        guard let colon = url.firstIndex(of: unit(":")), colon > 0, url.count >= colon + 3,
              url[colon + 1] == unit("/"), url[colon + 2] == unit("/") else { return nil }
        return origin(scheme: text(lower(Array(url[..<colon]))), authority: Array(url[(colon + 3)...]))
    }

    // https anywhere, plain http only on this device itself.
    private static func origin(scheme: String, authority: Units) -> String? {
        var host = lower(authority)
        var port = ""
        if let colon = host.lastIndex(of: unit(":")), colon > (host.lastIndex(of: unit("]")) ?? -1) {
            let digits = Array(host[(colon + 1)...])
            host = Array(host[..<colon])
            guard digits.count >= 1, digits.count <= 5, digits.allSatisfy(isDigit),
                  let number = Int(text(digits)), number <= 65535 else { return nil }
            port = ":" + text(digits)
        }
        if !isHost(host) { return nil }
        if scheme == "http" {
            let name = text(host)
            if name != "localhost" && name != "[::1]" && !isLoopbackV4(host) { return nil }
        } else if scheme != "https" {
            return nil
        }
        return scheme + "://" + text(host) + port
    }
}
