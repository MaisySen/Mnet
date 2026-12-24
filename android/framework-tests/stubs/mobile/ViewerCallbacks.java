package mobile;public interface ViewerCallbacks{void onFrame(byte[] jpeg);void onChat(String json);void onClosed();String videoCodecs();void onVideo(byte[] data,boolean key);}
