package au.fintex.mnet;

/**
 * Join details typed under Settings, Advanced, Manual setup, on their way to
 * the home page, which asks for the VPN disclosure and Android's permission
 * before anything is saved. Held in memory only: the key must never reach an
 * Intent, the saved page state or a file before the person agreed.
 */
final class PendingJoin {
    final String server, network, key, name;

    PendingJoin(String server, String network, String key, String name) {
        this.server = server;
        this.network = network;
        this.key = key == null ? "" : key;
        this.name = name;
    }

    private static PendingJoin waiting;

    static synchronized void hand(PendingJoin join) { waiting = join; }

    static synchronized PendingJoin take() {
        PendingJoin join = waiting;
        waiting = null;
        return join;
    }
}
