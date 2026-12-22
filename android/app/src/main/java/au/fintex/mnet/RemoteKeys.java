package au.fintex.mnet;

import android.view.inputmethod.EditorInfo;

/**
 * What a viewer types, into the text field that is open on this phone
 * (MnetAccessibilityService.type, Android 13 and later). Text, Enter or
 * Backspace, one at a time. Nothing here reads what the field holds.
 */
final class RemoteKeys {

    // The most text one event may type.
    static final int MAX_TEXT = 1000;

    /** The open field, through Android's input connection for the service. */
    interface Field {
        void commit(String text);
        void backspace();
        void editorAction(int action);
        void enter();
    }

    private RemoteKeys() {
    }

    /** Text (at most MAX_TEXT characters), or the key enter or backspace: one, never both. */
    static boolean valid(String text, String key) {
        boolean typed = text != null && !text.isEmpty(), named = key != null && !key.isEmpty();
        if (typed == named) return false;
        return typed ? text.length() <= MAX_TEXT : "enter".equals(key) || "backspace".equals(key);
    }

    /** Types into the field; false, doing nothing, with no field or nothing valid to type. */
    static boolean type(Field field, int imeOptions, String text, String key) {
        if (field == null || !valid(text, key)) return false;
        if (text != null && !text.isEmpty()) {
            field.commit(text);
        } else if ("backspace".equals(key)) {
            field.backspace();
        } else {
            int action = enterAction(imeOptions);
            if (action >= 0) field.editorAction(action);
            else field.enter();
        }
        return true;
    }

    /**
     * What Enter does in a field with these options: its own action (Search,
     * Go, Send, Next, Done), or -1 for the Enter key itself, as in a field
     * that takes several lines (IME_FLAG_NO_ENTER_ACTION) or names no action.
     */
    static int enterAction(int imeOptions) {
        if ((imeOptions & EditorInfo.IME_FLAG_NO_ENTER_ACTION) != 0) return -1;
        int action = imeOptions & EditorInfo.IME_MASK_ACTION;
        return action == EditorInfo.IME_ACTION_UNSPECIFIED || action == EditorInfo.IME_ACTION_NONE ? -1 : action;
    }
}
