package au.fintex.mnet;
import org.json.JSONArray;
import org.json.JSONObject;
import org.junit.*;
import org.junit.runner.RunWith;
import org.robolectric.*;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;

// The pure parts of device permissions on the phone: reading the engine's
// device view, what each row of Home shows and may do, the words for grants,
// notices and history, and what a missing or odd value means (nothing).
@RunWith(RobolectricTestRunner.class) @Config(manifest=Config.NONE,sdk=33)
public class PermissionsUnitsTest {
 static final java.util.TimeZone TZ=java.util.TimeZone.getTimeZone("Australia/Sydney");
 static final long NOW=AlwaysUntil.dayStart(2026,12,15,TZ)+(9*60+41)*60_000L;

 // The shape Sharing.View() returns (mobile/sharing_e2e_test.go TestSampleJSON), sample names only.
 static JSONObject view()throws Exception{
  return new JSONObject("{\"device\":{\"id\":\"enr_host\",\"name\":\"Bidur's Galaxy S23\",\"platform\":\"android\"},"
   +"\"grants\":[{\"kind\":\"mine\",\"id\":\"\",\"name\":\"\",\"level\":\"control\"},{\"kind\":\"person\",\"id\":\"usr_sam\",\"name\":\"Sam\",\"level\":\"view\"}],"
   +"\"people\":[{\"id\":\"usr_sam\",\"name\":\"Sam\"},{\"id\":\"usr_maya\",\"name\":\"Maya\"}],"
   +"\"devices\":[{\"id\":\"enr_pc\",\"name\":\"Bidur's PC\",\"platform\":\"windows\"},{\"id\":\"enr_ios\",\"name\":\"Bidur's iPhone\",\"platform\":\"ios\"}],"
   +"\"policy\":{\"always_allowed\":true},\"always_stop\":0,\"history\":[],\"notices\":[],"
   +"\"always\":[{\"kind\":\"person\",\"id\":\"usr_sam\",\"name\":\"Sam\",\"level\":\"view\",\"until\":"+(NOW+3_600_000L)+",\"new_device\":false}],"
   +"\"paused\":false,\"stale\":false,\"suspended\":false}");
 }

 @Test public void aDeviceViewIsReadAsTheEngineSendsIt()throws Exception{
  SharingView v=SharingView.parse(view().toString());
  assertTrue(v.known());
  assertEquals("enr_host",v.self.id);assertEquals("Bidur's Galaxy S23",v.self.name);
  assertEquals(2,v.grants.size());assertEquals("control",v.grant("mine","").level);assertEquals("view",v.grant("person","usr_sam").level);
  assertNull(v.grant("person","usr_maya"));
  assertEquals(2,v.people.size());assertEquals(2,v.devices.size());
  assertTrue(v.alwaysAllowed);assertFalse(v.paused);assertFalse(v.stale);
  SharingView.Always a=v.always("person","usr_sam");
  assertEquals("view",a.level);assertEquals(NOW+3_600_000L,a.until);
  assertNotNull("present and empty is a list",v.history);assertTrue(v.history.isEmpty());
 }

 // Deny when unsure: what is missing, malformed or unknown gives nothing.
 @Test public void missingOrOddValuesGiveNothing()throws Exception{
  for(String bad:new String[]{null,"","not json","[]","{}","{\"device\":5}"}){
   SharingView v=SharingView.parse(bad);
   assertFalse(String.valueOf(bad),v.known());assertTrue(v.grants.isEmpty());assertTrue(v.always.isEmpty());assertTrue(v.stale);
   assertFalse("no policy means not allowed",v.alwaysAllowed);
  }
  JSONObject j=view();
  j.getJSONArray("grants").put(new JSONObject().put("kind","person").put("id","usr_x").put("level","admin"))
   .put(new JSONObject().put("kind","friends").put("id","").put("level","view"))
   .put(new JSONObject().put("kind","person").put("id","usr_y"))
   .put(new JSONObject().put("kind","everyone").put("id","").put("level","none"));
  j.getJSONArray("always").put(new JSONObject().put("kind","person").put("id","usr_z").put("level","control").put("until",-4));
  j.remove("policy");j.remove("history");j.remove("notices");
  SharingView v=SharingView.parse(j.toString());
  assertEquals("only well formed grants above none",2,v.grants.size());
  assertNull(v.always("person","usr_z"));
  assertFalse(v.alwaysAllowed);
  assertNull("absent history is not the same as none",v.history);assertNull(v.notices);
 }

 @Test public void grantsReadAsThePrototypeSaysThem()throws Exception{
  SharingView v=SharingView.parse(view().toString());
  assertEquals("My devices",v.targetName("mine","","Fintex"));
  assertEquals("Everyone in Fintex",v.targetName("everyone","","Fintex"));
  assertEquals("Sam",v.targetName("person","usr_sam","Fintex"));
  assertEquals("Bidur's PC",v.targetName("device","enr_pc","Fintex"));
  assertEquals("Control · Ask me",v.grantSub(v.grant("mine",""),NOW,TZ,false));
  assertEquals("View · Always allow, until 10:41 am",v.grantSub(v.grant("person","usr_sam"),NOW,TZ,false));
  JSONObject j=view().put("paused",true);
  SharingView paused=SharingView.parse(j.toString());
  assertEquals("View · Always allow, paused",paused.grantSub(paused.grant("person","usr_sam"),NOW,TZ,false));
  j.getJSONArray("grants").put(new JSONObject().put("kind","everyone").put("id","").put("name","").put("level","see"));
  SharingView see=SharingView.parse(j.toString());
  assertEquals("See only",see.grantSub(see.grant("everyone",""),NOW,TZ,false));
  // One sentence per level, about the one it is given to.
  assertEquals("Your devices show this phone in their list. They can't open it.",SharingView.levelLine("mine","My devices","see"));
  assertEquals("Bidur's PC shows this phone in its list. It can't open it.",SharingView.levelLine("device","Bidur's PC","see"));
  assertEquals("Sam can see that this phone is there. They can't open it.",SharingView.levelLine("person","Sam","see"));
  assertEquals("Sam can watch this phone's screen.",SharingView.levelLine("person","Sam","view"));
  assertEquals("Your devices can watch, tap and scroll on this phone.",SharingView.levelLine("mine","My devices","control"));
 }

 @Test public void whenNobodyIsThereSaysWhatIsOn()throws Exception{
  SharingView v=SharingView.parse(view().toString());
  assertEquals("On for Sam.",v.alwaysSummary("Fintex"));
  JSONObject j=view();j.getJSONArray("always").put(new JSONObject().put("kind","device").put("id","enr_pc").put("name","Bidur's PC").put("level","control").put("until",JSONObject.NULL))
   .put(new JSONObject().put("kind","person").put("id","usr_maya").put("name","Maya").put("level","view").put("until",NOW+60_000));
  assertEquals("On for Sam and 2 others.",SharingView.parse(j.toString()).alwaysSummary("Fintex"));
  assertEquals("Paused for Sam.",SharingView.parse(view().put("paused",true).toString()).alwaysSummary("Fintex"));
  assertEquals("Off. Someone here taps Allow each time.",SharingView.parse(view().put("always",new JSONArray()).toString()).alwaysSummary("Fintex"));
  assertEquals("Fintex doesn't allow this. A workspace admin can change it in Multies.",
   SharingView.parse(view().put("policy",new JSONObject().put("always_allowed",false)).toString()).alwaysSummary("Fintex"));
  assertEquals(0L,SharingView.parse(j.toString()).always("device","enr_pc").until);
  // Without its server for a while the engine suspends Always allow: everyone is asked, and the page says so.
  SharingView held=SharingView.parse(view().put("suspended",true).toString());
  assertEquals("On hold for Sam. Until Mnet is reachable again, someone here taps Allow.",held.alwaysSummary("Fintex"));
  assertEquals("View \u00b7 Always allow, on hold",held.grantSub(held.grant("person","usr_sam"),NOW,TZ,false));
  assertTrue(held.onHold());assertFalse(SharingView.parse(view().toString()).onHold());
  assertFalse("nothing to hold",SharingView.parse(view().put("suspended",true).put("always",new JSONArray()).toString()).onHold());
 }

 // Notices: a session that opened without asking, and a device that joined.
 @Test public void noticesAndHistoryReadAsThePrototypeSaysThem()throws Exception{
  long start=NOW-30*60_000L, end=start+12*60_000L;
  JSONObject s=new JSONObject().put("id","ses_1").put("viewer","Sam").put("viewer_device","Sam's phone").put("level","view")
   .put("unattended",true).put("started_ms",start).put("ended_ms",end).put("ended_by","viewer");
  JSONObject live=new JSONObject(s.toString()).put("id","ses_2").put("ended_ms",0);
  JSONObject stopped=new JSONObject(s.toString()).put("id","ses_3").put("level","control").put("ended_by","host");
  JSONObject own=new JSONObject(s.toString()).put("id","ses_4").put("viewer","Bidur").put("viewer_device","Bidur's iPhone").put("unattended",false);
  JSONObject j=view();
  j.put("notices",new JSONArray().put(new JSONObject().put("kind","opened").put("session",s).put("device","Bidur's Galaxy S23"))
   .put(new JSONObject().put("kind","opened").put("session",live).put("device","Bidur's Galaxy S23"))
   .put(new JSONObject().put("kind","opened").put("session",stopped).put("device","Bidur's PC"))
   .put(new JSONObject().put("kind","joined").put("id","enr_new").put("name","Pixel 7").put("at_ms",start))
   .put(new JSONObject().put("kind","left").put("id","x")));
  j.put("history",new JSONArray().put(live).put(s).put(stopped).put(own));
  SharingView v=SharingView.parse(j.toString());
  java.util.List<SharingView.Notice> shown=v.shownNotices();
  assertEquals("a visit still going is the banner, and an unknown kind is skipped",3,shown.size());
  assertEquals("Sam viewed this phone",v.noticeTitle(shown.get(0),"Bidur"));
  assertEquals("Today at 9:11 am, for 12 minutes. Opened without asking.",v.noticeText(shown.get(0),NOW,TZ,false));
  assertEquals("Sam controlled Bidur's PC",v.noticeTitle(shown.get(1),"Bidur"));
  assertEquals("Today at 9:11 am, for 12 minutes. Opened without asking, then stopped here.",v.noticeText(shown.get(1),NOW,TZ,false));
  assertTrue(v.aboutThisPhone(shown.get(0)));assertFalse(v.aboutThisPhone(shown.get(1)));
  assertEquals("Pixel 7 joined your account",v.noticeTitle(shown.get(2),"Bidur"));
  assertEquals("Today at 9:11 am. It can ask to use your devices. It can't open them by itself.",v.noticeText(shown.get(2),NOW,TZ,false));
  // History: one line each, the person or, for one of the owner's own devices, the device.
  assertEquals("Viewing now",SharingView.historyLine(v.history.get(0)));
  assertEquals("Viewed · 12 minutes",SharingView.historyLine(v.history.get(1)));
  assertEquals("Controlled · 12 minutes, stopped here",SharingView.historyLine(v.history.get(2)));
  assertEquals("Sam",SharingView.who(v.history.get(1),"Bidur"));
  assertEquals("Bidur's iPhone",SharingView.who(v.history.get(3),"Bidur"));
  assertTrue(v.history.get(1).unattended);assertFalse(v.history.get(3).unattended);
  assertEquals("Opened without asking",SharingView.OPENED_WITHOUT_ASKING);
 }

 private static JSONObject peer(String name,String device,String owner,String ownerName,boolean online)throws Exception{
  return new JSONObject().put("name",name).put("device_name",device).put("owner_id",owner).put("owner_name",ownerName).put("online",online).put("ipv4","100.64.0."+(name.length()+2)).put("platform","windows");
 }

 // Home lists what is shared with this person, with what they may do. A peer
 // with nothing for them is never shown; in a workspace a missing value is nothing.
 @Test public void homeShowsWhatIsSharedAndNeverWhatIsNot()throws Exception{
  JSONObject st=new JSONObject().put("status","up").put("self",new JSONObject().put("owner_id","usr_bidur"));
  JSONArray peers=new JSONArray();
  peers.put(peer("bidur-pc","Bidur's PC","usr_bidur","Bidur",true).put("device_id","enr_pc").put("your_access","control").put("their_access","control").put("always_for_me","control"));
  peers.put(peer("sam-phone","Sam's phone","usr_sam","Sam",true).put("device_id","enr_sam").put("your_access","view").put("their_access","view").put("always_for_me","none"));
  peers.put(peer("maya-phone","Maya's phone","usr_maya","Maya",true).put("device_id","enr_maya").put("your_access","none").put("their_access","view"));
  peers.put(peer("odd-one","Odd","usr_maya","Maya",true).put("device_id","enr_odd").put("your_access","owner"));
  peers.put(peer("no-value","No value","usr_maya","Maya",true).put("device_id","enr_nv"));
  peers.put(peer("office","Office laptop","usr_maya","Maya",true).put("device_id","enr_office").put("your_access","see").put("their_access","view"));
  st.put("peers",peers);
  st.put("seen",new JSONArray().put(new JSONObject().put("device_id","enr_meet").put("device_name","Meeting room PC").put("owner_id","usr_maya").put("owner_name","Maya")
   .put("platform","windows").put("online",true).put("last_seen_ms",0).put("your_access","see"))
   .put(new JSONObject().put("device_id","enr_gone").put("device_name","Nothing").put("owner_id","usr_maya").put("your_access","none")));
  java.util.List<TeamList.Device> all=TeamList.devices(st,true);
  java.util.Set<String> labels=new java.util.TreeSet<>();for(TeamList.Device d:all)labels.add(d.label);
  assertEquals("[Bidur's PC, Meeting room PC, Office laptop, Sam's phone]",labels.toString());
  TeamList.Device pc=find(all,"Bidur's PC"),sam=find(all,"Sam's phone"),office=find(all,"Office laptop"),meet=find(all,"Meeting room PC");
  assertTrue(pc.viewable());assertTrue(pc.opensWithoutAsking());assertEquals("",pc.levelLabel(true));
  assertTrue(sam.viewable());assertFalse(sam.opensWithoutAsking());assertEquals("View only",sam.levelLabel(false));
  assertFalse("see only is never viewable",office.viewable());assertEquals("See only",office.levelLabel(false));
  assertFalse("a seen device has no address",meet.viewable());assertTrue(meet.seenOnly);assertNotEquals(meet.key(),office.key());
  assertEquals("Online · View only",TeamList.rowText(sam,false,NOW));
  assertEquals("Online",TeamList.rowText(pc,true,NOW));
  // A server from before permissions: the engine gives the owner's own devices Control and leaves
  // everyone else out, with no enrollment ids. One's own devices stay listed and can be opened.
  JSONObject older=new JSONObject().put("status","up").put("self",new JSONObject().put("owner_id","usr_bidur")).put("peers",new JSONArray()
   .put(peer("bidur-pc","Bidur's PC","usr_bidur","Bidur",true).put("your_access","control").put("their_access","control").put("always_for_me","none")));
  java.util.List<TeamList.Device> mine=TeamList.devices(older,true);
  assertEquals(1,mine.size());assertTrue(mine.get(0).viewable());assertFalse(mine.get(0).opensWithoutAsking());
  // An invite network has no such values and is shown as before.
  JSONObject invite=new JSONObject().put("status","up").put("peers",new JSONArray().put(peer("box","Box","","",true)));
  java.util.List<TeamList.Device> old=TeamList.devices(invite,false);
  assertEquals(1,old.size());assertTrue(old.get(0).viewable());assertEquals("",old.get(0).levelLabel(false));
  assertTrue("seen is a workspace list only",TeamList.devices(new JSONObject(invite.toString()).put("seen",st.getJSONArray("seen")),false).size()==1);
 }

 private static TeamList.Device find(java.util.List<TeamList.Device> all,String label){for(TeamList.Device d:all)if(d.label.equals(label))return d;throw new AssertionError(label);}

 // The line under View screen in a device's sheet.
 @Test public void theSheetSaysWhyAndWhatHappens()throws Exception{
  TeamList.Device sam=new TeamList.Device(peer("sam-phone","Sam's phone","usr_sam","Sam",true).put("device_id","e").put("your_access","view").put("always_for_me","none").put("platform","android"));
  TeamList.Device samCtl=new TeamList.Device(peer("sam-phone","Sam's phone","usr_sam","Sam",true).put("device_id","e").put("your_access","control").put("always_for_me","none").put("platform","android"));
  TeamList.Device see=new TeamList.Device(peer("meet","Meeting room PC","usr_maya","Maya",true).put("device_id","m").put("your_access","see"));
  TeamList.Device pc=new TeamList.Device(peer("pc","Bidur's PC","usr_me","Bidur",true).put("device_id","p").put("your_access","control").put("always_for_me","control"));
  TeamList.Device ownAsk=new TeamList.Device(peer("pc","Bidur's PC","usr_me","Bidur",true).put("device_id","p").put("your_access","control").put("always_for_me","none"));
  TeamList.Device ownNone=new TeamList.Device(peer("pc","Bidur's PC","usr_me","Bidur",true).put("device_id","p").put("your_access","see"));
  TeamList.Device iphone=new TeamList.Device(peer("ip","Bidur's iPhone","usr_me","Bidur",true).put("device_id","i").put("your_access","see").put("platform","ios"));
  assertEquals("Sam taps Allow each time. To control it too, ask Sam.",TeamList.hint(sam,false,true));
  assertEquals("Sam taps Allow each time.",TeamList.hint(samCtl,false,true));
  assertEquals("You can see this PC is there. To view it, ask Maya.",TeamList.hint(see,false,true));
  assertEquals("Opens without asking. You only confirm it's you.",TeamList.hint(pc,true,true));
  assertEquals("This phone has no screen lock, so someone there has to tap Allow.",TeamList.hint(pc,true,false));
  assertEquals("Someone at the PC has to tap Allow. To skip that, turn on Always allow there.",TeamList.hint(ownAsk,true,true));
  assertEquals("Nobody can open this device right now. Change that on the device.",TeamList.hint(ownNone,true,true));
  assertEquals("An iPhone's screen can't be opened from another device. Apple doesn't allow it.",TeamList.hint(iphone,true,true));
  assertTrue("confirm first only when it opens without asking and the phone can confirm",TeamList.confirmFirst(pc,true));
  assertFalse(TeamList.confirmFirst(pc,false));assertFalse(TeamList.confirmFirst(ownAsk,true));
 }
}
