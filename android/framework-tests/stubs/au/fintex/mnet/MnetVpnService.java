package au.fintex.mnet;public class MnetVpnService{static final String VPN_DISCLOSURE_KEY="vpn_disclosure_v1";static final String JOINED_KEY="joined_once";public static final String ACTION_STATUS="au.fintex.mnet.STATUS", EXTRA_STATUS="status_json", EXTRA_ALWAYS_ON="always_on";static final String ACTION_REFRESH="refresh";public static mobile.Node node;public static mobile.Node currentNode(){return node;}public static volatile String lastStatus;public static volatile boolean lastAlwaysOn;static final String RUN_MARK_KEY="vpn_run_boot", INTERRUPTED_KEY="vpn_interrupted";public static volatile boolean alive;static boolean alive(){return alive;}static String lastStatus(){return lastStatus;}static boolean lastAlwaysOn(){return lastAlwaysOn;}
 // Leaving a network waits here until no run can still write the engine's identity. Tests say whether the stop happens.
 public static volatile boolean stops=true;public static final java.util.List<String> events=new java.util.concurrent.CopyOnWriteArrayList<>();
 static boolean awaitStopped(long millis)throws InterruptedException{events.add("await-stopped");return stops;}
 static void forgetStatus(){lastStatus=null;lastAlwaysOn=false;}
}
