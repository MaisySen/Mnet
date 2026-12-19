package mobile;
public class Node {
 public SessionConnect lastConnect;
 public SessionConnect newSessionConnect(){lastConnect=new SessionConnect(this);return lastConnect;}
 public boolean closed; public int statusReads;
 public String prepare(String server,String network,String name,String key){return "100.64.0.2";}
 public void start(long fd,String server,String network,String name,String key){}
 public String status(){statusReads++;return "{\"status\":\"up\",\"dns_ready\":true,\"ipv4\":\"100.64.0.2\"}";}
 public void close(){closed=true;}
 // mobile/failure.go: why the last prepare/start failed, empty after a success.
 public volatile String failureCode="";
 public String lastFailureCode(){return failureCode;}
 public void startSessionHost(HostCallbacks c){}
 public void startSessionHostWithControl(HostCallbacks c,ControlCallbacks control){}
 public String wireSession="fixture-session",wireRequest="fixture-request",wireState="unavailable";public long wireRevision=1;
 public String sessionControlStatus(){return "{\"session\":\""+wireSession+"\",\"request\":\""+wireRequest+"\",\"revision\":"+wireRevision+",\"state\":\""+wireState+"\"}";}
 public void decideSessionControl(String session,String request,boolean allow){if(!wireSession.equals(session)||!wireRequest.equals(request)||!(wireState.equals("pending")||wireState.equals("paused")))throw new IllegalStateException();wireState=allow?"allowed":"declined";wireRevision++;}
 // mobile/session.go hostControlFor: every decision names the request it is for, and an older one is refused.
 private void current(String session,String request){if(!wireSession.equals(session)||!wireRequest.equals(request))throw new IllegalStateException("stale control decision");}
 public void pauseSessionControl(String session,String request){current(session,request);if(!wireState.equals("allowed"))throw new IllegalStateException();wireState="paused";wireRevision++;}
 public void revokeSessionControl(String session,String request){current(session,request);wireState="revoked";wireReason="";wireRevision++;}
 // mobile/session.go RefuseSessionControlForSetting: the viewer is told the host must turn on a setting first.
 public String wireReason="";
 public void refuseSessionControlForSetting(String session,String request){current(session,request);if(wireState.equals("pending")||wireState.equals("paused"))wireState="declined";else if(wireState.equals("allowed"))wireState="revoked";else throw new IllegalStateException();wireReason="host-setting";wireRevision++;}
 // mobile/mobile.go: Leave stops the node, tells the server and deletes the saved identity. It throws only if the identity could not be removed.
 public volatile int leaves;
 public void leave()throws Exception{leaves++;}
 // Cheap, any thread, nothing when not running.
 public volatile int networkChanges;
 public void networkChanged(){networkChanges++;}
 // mobile/mobile.go: the phone's own addresses, one per line, before start and before each NetworkChanged.
 public volatile String localAddresses;
 public void setLocalAddresses(String list){localAddresses=list;}
 public volatile int hostStops;
 public void stopSessionHost(){hostStops++;}
 // mobile/session.go RefreshControlInputs: asks the app again which input it takes and tells the viewer.
 public volatile int inputRefreshes;
 public void refreshControlInputs(){inputRefreshes++;}
 public SessionViewer connectSession(String peer,ViewerCallbacks callback){return new SessionViewer();}
 public SessionViewer connectSessionWithControl(String peer,ViewerCallbacks callback,ControlCallbacks control){return connectSession(peer,callback);}
 // mobile/hosted.go and mobile/session.go: the permission calls, recorded. startSharing goes through
 // startSessionHostWithControl so tests that watch the older call still see the start.
 public volatile SharingCallbacks sharing;
 public final java.util.List<String> sharingCalls=new java.util.concurrent.CopyOnWriteArrayList<>();
 public void startSharing(HostCallbacks c,ControlCallbacks control,SharingCallbacks s)throws Exception{if(s==null)throw new Exception("sharing callbacks required");sharing=s;sharingCalls.add("start");startSessionHostWithControl(c,control);}
 public void endActiveSession(boolean pause){sharingCalls.add("end "+pause);}
 public void pauseAlways(){sharingCalls.add("pause");}
 // What each dial said about the person being confirmed, in order.
 public final java.util.List<Boolean> verified=new java.util.concurrent.CopyOnWriteArrayList<>();
 public SessionViewer connectSessionVerified(String peer,boolean userVerified,ViewerCallbacks callback,ControlCallbacks control){verified.add(userVerified);return connectSessionWithControl(peer,callback,control);}
 // mobile/resume.go: coming back with a ticket. Tests choose the answer; every ticket is recorded.
 public final java.util.List<String> resumes=new java.util.concurrent.CopyOnWriteArrayList<>();
 public SessionViewer resumeSession(String peer,String ticket,ViewerCallbacks callback,ControlCallbacks control)throws Exception{resumes.add(ticket);throw new Exception("The session ended.");}
}
