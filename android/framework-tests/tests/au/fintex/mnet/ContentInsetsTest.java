package au.fintex.mnet;

import android.app.Activity;
import android.graphics.Rect;
import android.view.View;
import android.view.WindowInsets;
import org.junit.Test;
import org.junit.runner.RunWith;
import org.robolectric.Robolectric;
import org.robolectric.RobolectricTestRunner;
import org.robolectric.annotation.Config;
import static org.junit.Assert.*;

@RunWith(RobolectricTestRunner.class)
@Config(sdk = {24, 25, 26, 33}, manifest = Config.NONE)
public class ContentInsetsTest {
    @Test public void preservesBaseAndDoesNotAccumulate() {
        Activity activity = Robolectric.buildActivity(Activity.class).setup().get();
        View root = new View(activity);
        root.setPadding(7, 11, 13, 17);
        ContentInsets.install(root);
        assertTrue((root.getSystemUiVisibility() & View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR) != 0);
        if (android.os.Build.VERSION.SDK_INT >= 26) assertTrue((root.getSystemUiVisibility() & View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR) != 0);
        WindowInsets insets = new WindowInsets(new Rect(2, 24, 3, 40));
        assertSame(insets, root.dispatchApplyWindowInsets(insets));
        assertEquals(9, root.getPaddingLeft());
        assertEquals(35, root.getPaddingTop());
        assertEquals(16, root.getPaddingRight());
        assertEquals(57, root.getPaddingBottom());
        root.dispatchApplyWindowInsets(insets);
        assertEquals(35, root.getPaddingTop());
        assertEquals(57, root.getPaddingBottom());
        root.dispatchApplyWindowInsets(new WindowInsets(new Rect()));
        assertEquals(11, root.getPaddingTop());
        assertEquals(17, root.getPaddingBottom());
    }
    // The bar icons follow the page under them: dark on a light page, light on
    // a dark one, with the old flags and, from API 30, the window's controller.
    @Test @Config(sdk = {24, 26, 30, 33}) public void barIconsFollowThePageUnderThem() {
        Activity activity = Robolectric.buildActivity(Activity.class).setup().get();
        View root = new View(activity);
        int light = View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR | (android.os.Build.VERSION.SDK_INT >= 26 ? View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR : 0);
        ContentInsets.install(root, activity.getWindow(), false);
        assertEquals("a dark page kept dark icons", 0, root.getSystemUiVisibility() & light);
        if (android.os.Build.VERSION.SDK_INT >= 30) assertEquals(0, activity.getWindow().getInsetsController().getSystemBarsAppearance()
                & android.view.WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS);
        ContentInsets.bars(root, activity.getWindow(), true);
        assertEquals("a light page has no dark icons", light, root.getSystemUiVisibility() & light);
        if (android.os.Build.VERSION.SDK_INT >= 30) assertTrue((activity.getWindow().getInsetsController().getSystemBarsAppearance()
                & android.view.WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS) != 0);
    }
    @Test @Config(sdk = {26, 33}, qualifiers = "night") public void everyPageInDarkModeHasLightIcons() {
        for (Class<? extends Activity> page : java.util.Arrays.asList(MainActivity.class, SettingsActivity.class, HostingActivity.class)) {
            Activity activity = Robolectric.buildActivity(page).setup().get();
            View root = ((android.view.ViewGroup) activity.findViewById(android.R.id.content)).getChildAt(0);
            assertEquals(page.getSimpleName() + " keeps dark icons on a dark page", 0, root.getSystemUiVisibility() & View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR);
            assertEquals(0, root.getSystemUiVisibility() & View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR);
        }
    }
    @Test @Config(sdk = {26, 33}) public void everyPageInLightModeHasDarkIcons() {
        for (Class<? extends Activity> page : java.util.Arrays.asList(MainActivity.class, SettingsActivity.class, HostingActivity.class)) {
            Activity activity = Robolectric.buildActivity(page).setup().get();
            View root = ((android.view.ViewGroup) activity.findViewById(android.R.id.content)).getChildAt(0);
            assertTrue(page.getSimpleName() + " has light icons on a light page", (root.getSystemUiVisibility() & View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR) != 0);
        }
    }
    // While viewing, the page is black in light mode too: the icons turn light and the bars black.
    @Test @Config(sdk = {26, 33}) public void theViewingPageHasLightIconsOnBlack() throws Exception {
        MnetVpnService.node = null;
        ViewerActivity activity = Robolectric.buildActivity(ViewerActivity.class, new android.content.Intent().putExtra("peer_ip", "100.64.0.3")).setup().get();
        View root = ((android.view.ViewGroup) activity.findViewById(android.R.id.content)).getChildAt(0);
        assertTrue("asking is a light page", (root.getSystemUiVisibility() & View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR) != 0);
        java.lang.reflect.Field answered = ViewerActivity.class.getDeclaredField("answered"); answered.setAccessible(true); answered.set(activity, true);
        java.lang.reflect.Method show = ViewerActivity.class.getDeclaredMethod("showPage"); show.setAccessible(true); show.invoke(activity);
        assertEquals("dark icons on the black viewing page", 0, root.getSystemUiVisibility() & View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR);
        assertEquals(android.graphics.Color.BLACK, activity.getWindow().getStatusBarColor());
        assertEquals(android.graphics.Color.BLACK, activity.getWindow().getNavigationBarColor());
    }
    @Test public void actualMainActivityInstallsInsets() {
        MainActivity activity = Robolectric.buildActivity(MainActivity.class).setup().get();
        View root = ((android.view.ViewGroup) activity.findViewById(android.R.id.content)).getChildAt(0);
        int base = root.getPaddingTop();
        root.dispatchApplyWindowInsets(new WindowInsets(new Rect(0, 24, 0, 40)));
        assertEquals(base + 24, root.getPaddingTop());
    }
    @Test public void actualHostingActivityInstallsInsets() {
        HostingActivity activity = Robolectric.buildActivity(HostingActivity.class).setup().get();
        View root = ((android.view.ViewGroup) activity.findViewById(android.R.id.content)).getChildAt(0);
        int base = root.getPaddingBottom();
        root.dispatchApplyWindowInsets(new WindowInsets(new Rect(0, 24, 0, 40)));
        assertEquals(base + 40, root.getPaddingBottom());
    }
    @Test @Config(sdk = 33) public void keyboardUsesMaxRatherThanAddingNavigation() {
        Activity activity = Robolectric.buildActivity(Activity.class).setup().get();
        View root = new View(activity);
        root.setPadding(5, 6, 7, 8);
        ContentInsets.install(root);
        assertTrue((root.getSystemUiVisibility() & View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR) != 0);
        if (android.os.Build.VERSION.SDK_INT >= 26) assertTrue((root.getSystemUiVisibility() & View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR) != 0);
        WindowInsets insets = new WindowInsets.Builder()
            .setInsets(WindowInsets.Type.systemBars(), android.graphics.Insets.of(0, 24, 0, 30))
            .setInsets(WindowInsets.Type.ime(), android.graphics.Insets.of(0, 0, 0, 300))
            .setInsets(WindowInsets.Type.displayCutout(), android.graphics.Insets.of(10, 40, 0, 0))
            .build();
        root.dispatchApplyWindowInsets(insets);
        assertEquals(15, root.getPaddingLeft());
        assertEquals(46, root.getPaddingTop());
        assertEquals(308, root.getPaddingBottom());
    }
}
