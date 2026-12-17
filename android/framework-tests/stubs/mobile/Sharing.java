package mobile;
// mobile/sharing.go, faked. Tests set the view and the error of the next call; every call is recorded.
public class Sharing {
 public volatile String view="{}";
 public volatile String error;
 public final java.util.List<String> calls=new java.util.concurrent.CopyOnWriteArrayList<>();
 private void call(String what)throws Exception{calls.add(what);String e=error;if(e!=null)throw new Exception(e);}
 public String view(){return view;}
 public void refresh()throws Exception{call("refresh");}
 public void setGrant(String kind,String id,String level)throws Exception{call("grant "+kind+" "+id+" "+level);}
 public void rename(String name)throws Exception{call("rename "+name);}
 public void setAlways(String kind,String id,String level,long untilMS)throws Exception{call("always "+kind+" "+id+" "+level+" "+untilMS);}
 public void clearAlways(String kind,String id)throws Exception{call("clear "+kind+" "+id);}
 public void resumeAlways()throws Exception{call("resume");}
 public void markSeen(String sessions,String joins)throws Exception{call("seen "+sessions+" "+joins);}
 public void removeDevice(String id)throws Exception{call("remove "+id);}
}
