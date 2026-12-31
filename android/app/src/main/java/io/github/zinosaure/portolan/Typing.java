package io.github.zinosaure.portolan;

import android.text.InputType;
import android.text.TextUtils;
import android.view.KeyEvent;
import android.view.View;
import android.view.inputmethod.BaseInputConnection;
import android.view.inputmethod.EditorInfo;

/** The keyboard of the phone, for what is not a field of Android. It believes it writes in one for passwords: no suggestions, and nothing is learnt from it. */
final class Typing extends BaseInputConnection {
    interface Hands {
        void write(String text);

        void erase(int letters);

        /** Several lines, from the clipboard of the keyboard. */
        void pasted(String text);

        boolean key(KeyEvent event);
    }

    private final Hands hands;
    private String composing = "";

    Typing(View view, EditorInfo about, Hands hands) {
        super(view, false);
        this.hands = hands;
        about.inputType = InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS;
        about.imeOptions = EditorInfo.IME_FLAG_NO_FULLSCREEN | EditorInfo.IME_FLAG_NO_EXTRACT_UI | EditorInfo.IME_ACTION_NONE | EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING;
    }

    /** Some keyboards write a word little by little: what is on the other side follows, taking back what has changed. */
    private void become(String text) {
        int same = 0;

        while (same < Math.min(text.length(), composing.length()) && text.charAt(same) == composing.charAt(same)) {
            same++;
        }
        int gone = composing.codePointCount(same, composing.length());

        if (gone > 0) {
            hands.erase(gone);
        }

        if (same < text.length()) {
            hands.write(text.substring(same));
        }
    }

    @Override
    public boolean setComposingText(CharSequence text, int cursor) {
        become(text.toString());
        composing = text.toString();

        return true;
    }

    @Override
    public boolean finishComposingText() {
        composing = "";

        return true;
    }

    @Override
    public boolean commitText(CharSequence text, int cursor) {
        if (text.length() > 1 && TextUtils.indexOf(text, '\n') >= 0) {
            become("");
            hands.pasted(text.toString());
        } else {
            become(text.toString());
        }
        composing = "";

        return true;
    }

    @Override
    public boolean deleteSurroundingText(int before, int after) {
        if (before > 0) {
            hands.erase(Math.min(before, 1000));
        }

        return true;
    }

    @Override
    public boolean sendKeyEvent(KeyEvent event) {
        return hands.key(event);
    }
}
