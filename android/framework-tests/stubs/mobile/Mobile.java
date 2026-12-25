package mobile;
public class Mobile {
 public static volatile java.util.function.Supplier<Node> factory=Node::new;
 public static Node newNode(String path){return factory.get();}
 public static volatile Sharing sharing=new Sharing();
 public static Sharing newSharing(String dir)throws Exception{if(dir==null||dir.isEmpty())throw new Exception("state dir required");return sharing;}
 // mobile/multies.go, faked. Tests choose each answer; every call is recorded.
 // An error is thrown as the Go side does: its message starts with the kind.
 public static final java.util.List<String> calls=new java.util.concurrent.CopyOnWriteArrayList<>();
 public static volatile String config,configError,beginLink,beginError,result,enrollError;
 public static volatile boolean pending;
 static{reset();}
 public static void reset(){calls.clear();sharing=new Sharing();config="{\"enabled\":true,\"multies_url\":\"https://multies.example\"}";configError=null;
  beginLink="https://multies.example/mnet/authorize?redirectUri=mnet%3A%2F%2Fmulties%2Fcallback&state=fixture-state";beginError=null;
  result="{\"server\":\"https://control.example\",\"network\":\"net_fixture\",\"name\":\"fixture-phone\",\"device_name\":\"Fixture Phone\",\"workspace_name\":\"Fintex\",\"owner_name\":\"Priya\"}";
  enrollError=null;pending=false;update="";updateError=null;downloadError=null;}
 public static volatile String update,updateError,downloadError;
 public static String checkForUpdate(String control,String platform,long build)throws Exception{calls.add("update "+control+" "+platform+" "+build);if(updateError!=null)throw new Exception(updateError);return update;}
 public static void downloadUpdate(String control,String update,String path)throws Exception{calls.add("download "+update);if(downloadError!=null)throw new Exception(downloadError);java.nio.file.Files.write(java.nio.file.Paths.get(path),new byte[]{1,2,3});}
 public static String multiesConfig(String control)throws Exception{calls.add("config");if(configError!=null)throw new Exception(configError);return config;}
 public static String multiesBeginSignIn(String dir,String control,String multies,String label)throws Exception{calls.add("begin "+multies+" "+label);if(beginError!=null)throw new Exception(beginError);pending=true;return beginLink;}
 public static boolean multiesPendingSignIn(String dir){return pending;}
 public static void multiesCancelSignIn(String dir){pending=false;}
 public static String multiesCompleteSignIn(String dir,String link)throws Exception{calls.add("complete "+link);return enrolled();}
 public static String multiesRetrySignIn(String dir)throws Exception{calls.add("retry");return enrolled();}
 public static String multiesAddDevice(String dir,String control,String link,String label)throws Exception{calls.add("add "+link);return enrolled();}
 private static String enrolled()throws Exception{if(enrollError!=null){String e=enrollError;if(!e.startsWith("multies-unreachable")&&!e.startsWith("unreachable"))pending=false;throw new Exception(e);}pending=false;return result;}
}
