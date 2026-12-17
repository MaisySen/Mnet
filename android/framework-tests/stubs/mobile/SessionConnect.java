package mobile;
public class SessionConnect {
 private final Node node;
 public volatile boolean canceled;
 public SessionConnect(Node owner){node=owner;}
 public SessionViewer connectWithControl(String peer,ViewerCallbacks cb,ControlCallbacks control){
  if(canceled)throw new IllegalStateException("canceled");
  SessionViewer v=node.connectSessionWithControl(peer,cb,control);
  if(canceled){v.close();throw new IllegalStateException("canceled");}
  return v;
 }
 public SessionViewer connectSessionVerified(String peer,boolean userVerified,ViewerCallbacks cb,ControlCallbacks control){
  if(canceled)throw new IllegalStateException("canceled");
  SessionViewer v=node.connectSessionVerified(peer,userVerified,cb,control);
  if(canceled){v.close();throw new IllegalStateException("canceled");}
  return v;
 }
 public SessionViewer resumeSession(String peer,String ticket,ViewerCallbacks cb,ControlCallbacks control)throws Exception{
  if(canceled)throw new IllegalStateException("canceled");
  SessionViewer v=node.resumeSession(peer,ticket,cb,control);
  if(canceled){v.close();throw new IllegalStateException("canceled");}
  return v;
 }
 public void cancel(){canceled=true;}
}
