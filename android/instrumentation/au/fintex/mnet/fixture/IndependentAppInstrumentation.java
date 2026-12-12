package au.fintex.mnet.fixture;
import android.app.*;
import android.os.*;
import java.net.*;
import java.io.*;
import java.security.*;
import java.util.*;
// Runs in the separately installed fixture app UID, not the VPN app process.
public class IndependentAppInstrumentation extends Instrumentation {
 private String peer;
 private String stage="created";
 private String initialNetwork="";
 // When Android told this process what it may use, measured from its start.
 // It only listens: nothing waits on it, and it cannot change the verdict.
 private final long started=SystemClock.elapsedRealtime();
 private volatile long probeMs=-1,availableMs=-1,blockedMs=-1,unblockedMs=-1,sendAllowedMs=-1;
 private void watchNetwork(){
  try{getTargetContext().getSystemService(android.net.ConnectivityManager.class).registerDefaultNetworkCallback(new android.net.ConnectivityManager.NetworkCallback(){
   @Override public void onAvailable(android.net.Network network){if(availableMs<0)availableMs=SystemClock.elapsedRealtime()-started;}
   @Override public void onBlockedStatusChanged(android.net.Network network,boolean blocked){long at=SystemClock.elapsedRealtime()-started;if(blocked){if(blockedMs<0)blockedMs=at;}else if(unblockedMs<0)unblockedMs=at;}
  });}catch(Exception ignored){}
 }
 // Android 16 reports a just-started process's default network as blocked
 // for its first tens of milliseconds and refuses its packets meanwhile;
 // Android 14 never reports that. Wait for Android's own word that this
 // process may use the network, for at most ten seconds, then go on either
 // way. The lookup that follows is still one try and still fails the run.
 private void awaitAllowed(){
  long deadline=SystemClock.elapsedRealtime()+10000;
  while(unblockedMs<0&&SystemClock.elapsedRealtime()<deadline)SystemClock.sleep(5);
 }
 // After a refused lookup only: how long until this process may send at
 // all. One datagram to the discard port of the resolver address, repeated
 // until the system accepts it. It reads no answer and proves nothing.
 private void measureSendAllowed(){
  long deadline=SystemClock.elapsedRealtime()+10000;
  while(SystemClock.elapsedRealtime()<deadline){
   try(DatagramSocket socket=new DatagramSocket()){socket.send(new DatagramPacket(new byte[1],1,InetAddress.getByAddress(new byte[]{(byte)198,18,0,53}),9));sendAllowedMs=SystemClock.elapsedRealtime()-started;return;}
   catch(Exception refused){SystemClock.sleep(50);}
  }
 }
 private String timing(){return " indProbeMs="+probeMs+" indAvailableMs="+availableMs+" indBlockedMs="+blockedMs+" indUnblockedMs="+unblockedMs+" indSendAllowedMs="+sendAllowedMs;}
 public void onCreate(Bundle args){super.onCreate(args);peer=args.getString("peer");start();}
 public void onStart(){
  Bundle result=new Bundle();boolean dnsPassed=false,tcpPassed=false,osDnsPassed=false;Throwable dnsFailure=null;
  try{
   DNSProof.configureTrace(new File(getTargetContext().getFilesDir(),"fixture-dns-sockets.json"));
   watchNetwork();awaitAllowed();
   initialNetwork=NetworkSnapshot.capture(getTargetContext());stage="os-udp-tcp-dns";
   probeMs=SystemClock.elapsedRealtime()-started;
   try{DNSProof.verify(peer);dnsPassed=true;osDnsPassed=true;}catch(Exception failure){
    dnsFailure=failure;
    // Test ordinary OS hostname lookup even when raw UDP/53 is refused.
    // Keep the original raw transport failure and overall failed verdict.
    try{DNSProof.verifySystem(peer,null);osDnsPassed=true;}catch(Exception ignored){}
    measureSendAllowed();
   }
   // A DNS failure is still an overall failure. Independently test numeric-IP
   // TCP so diagnostics distinguish resolver-only from all-traffic failures.
   hashRoundTrip();hashRoundTrip();tcpPassed=true;
   if(dnsFailure!=null){stage="os-udp-tcp-dns";throw dnsFailure;}
   result.putString("summary","PASS independent app unbound TCP bidirectional4MiB twice and OS/UDP/TCP DNS"+timing());finish(Activity.RESULT_OK,result);
  }catch(Throwable e){result.putString("summary","FAIL independent app stage="+stage+" type="+e.getClass().getSimpleName()+" independentDNSPassed="+dnsPassed+" independentOSDNSPassed="+osDnsPassed+" independentTCPPassed="+tcpPassed+DNSProof.failureDiagnostics(dnsFailure!=null?dnsFailure:e)+timing()+" before"+initialNetwork+" after"+NetworkSnapshot.capture(getTargetContext()));finish(Activity.RESULT_CANCELED,result);}
 }

    private void hashRoundTrip() throws Exception {
        stage = "mesh-hash-round-trip";
        // This address has no host TCP listener. Reaching it requires the real
        // Android VPN fd, WireGuard and the Go peer's userspace network stack.
        byte[] sent = new byte[4 << 20];
        byte[] unit = "kernel-peer-proof".getBytes("UTF-8");
        for (int i = 0; i < sent.length; i++) sent[i] = unit[i % unit.length];
        try (Socket socket = new Socket()) {
            stage = "mesh-tcp-local-bind";

            stage = "mesh-tcp-connect";
            socket.connect(new InetSocketAddress(peer, 45993), 45000);
            socket.setSoTimeout(45000);
            stage = "mesh-outbound-send";
            socket.getOutputStream().write(sent);
            DataInputStream input = new DataInputStream(socket.getInputStream());
            stage = "mesh-outbound-hash-read";
            byte[] hash = new byte[32]; input.readFully(hash);
            if (!Arrays.equals(hash, MessageDigest.getInstance("SHA-256").digest(sent))) throw new IOException("outbound digest mismatch");
            stage = "mesh-reverse-read";
            byte[] reverse = new byte[4 << 20]; input.readFully(reverse);
            byte[] expectedUnit = "reverse-native-peer-proof".getBytes("UTF-8");
            for (int i = 0; i < reverse.length; i++) if (reverse[i] != expectedUnit[i % expectedUnit.length]) throw new IOException("reverse bytes mismatch");
            stage = "mesh-reverse-hash-send";
            socket.getOutputStream().write(MessageDigest.getInstance("SHA-256").digest(reverse));
            if (input.readByte() != 'O' || input.readByte() != 'K') throw new IOException("reverse acknowledgment mismatch");
        }
    }
}
