package io.github.zinosaure.portolan;

import android.content.Context;
import android.view.HapticFeedbackConstants;
import android.view.InputDevice;
import android.view.KeyCharacterMap;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.SurfaceView;
import android.view.ViewConfiguration;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputConnection;
import android.view.inputmethod.InputMethodManager;

import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;

/** The screen of an application, and the hands on it: a finger, as Fingers understands it, a real mouse, and keys. */
final class RemoteView extends SurfaceView implements KeyBar.Hands {
    interface Hands {
        void send(int kind, byte[] body);

        /** Ctrl or Alt are held, or not any more. */
        void changed();
    }

    private static final int MIDDLE = 2; // of a mouse, with those of Fingers
    private static final int SHIFT = 0xffe1, CONTROL = 0xffe3, ALTERNATE = 0xffe9; // the keys of X11

    private final Fingers fingers;
    private final Runnable rest = this::rested;
    private Hands hands;
    private int first; // the finger that landed first, as Android numbers them
    private int pressed; // the button of a real mouse
    private boolean ctrl, alt;

    RemoteView(Context context) {
        super(context);
        fingers = new Fingers(this::finger, ViewConfiguration.get(context).getScaledTouchSlop(), Ui.dp(context, 24), ViewConfiguration.getDoubleTapTimeout(), Ui.dp(context, 22));
        setFocusable(true);
        setFocusableInTouchMode(true);
    }

    void with(Hands hands) {
        this.hands = hands;
    }

    @Override
    protected void onSizeChanged(int width, int height, int oldWidth, int oldHeight) {
        super.onSizeChanged(width, height, oldWidth, oldHeight);
        fingers.size(width, height);
        look();
    }

    /** As close as the fingers want. */
    private void look() {
        setScaleX(fingers.scale);
        setScaleY(fingers.scale);
        setTranslationX(fingers.shiftX);
        setTranslationY(fingers.shiftY);
    }

    // Fingers

    private void finger(int what, int button, float x, float y) {
        int across = Math.max(0, Math.min(65535, (int) (x * 65536 / Math.max(1, getWidth())))), down = Math.max(0, Math.min(65535, (int) (y * 65536 / Math.max(1, getHeight()))));
        hands.send(AppStream.FINGER, ByteBuffer.allocate(6).put((byte) what).put((byte) button).putShort((short) across).putShort((short) down).array());
    }

    private void rested() {
        if (fingers.rest()) {
            performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
        }
    }

    @Override
    public boolean onTouchEvent(MotionEvent event) {
        if (hands == null) {
            return false;
        }

        if (event.getToolType(0) == MotionEvent.TOOL_TYPE_MOUSE) {
            return mouse(event);
        }

        if (event.getActionMasked() == MotionEvent.ACTION_DOWN) {
            first = event.getPointerId(0);
        }
        int at = event.findPointerIndex(first); // -1 once it has left before the others
        float x = event.getX(Math.max(0, at)), y = event.getY(Math.max(0, at));

        if (event.getActionMasked() != MotionEvent.ACTION_MOVE) {
            removeCallbacks(rest);
        }

        switch (event.getActionMasked()) {
            case MotionEvent.ACTION_DOWN -> {
                fingers.down(x, y, event.getEventTime());
                postDelayed(rest, ViewConfiguration.getLongPressTimeout());
            }
            case MotionEvent.ACTION_POINTER_DOWN -> fingers.another();
            case MotionEvent.ACTION_MOVE -> {
                fingers.move(x, y);

                if (event.getPointerCount() > 1) {
                    fingers.two(event.getX(0), event.getY(0), event.getX(1), event.getY(1));
                    look();
                }
            }
            case MotionEvent.ACTION_POINTER_UP -> fingers.left(event.getActionIndex() == at, x, y);
            case MotionEvent.ACTION_UP -> fingers.up(x, y, event.getEventTime());
            case MotionEvent.ACTION_CANCEL -> fingers.cancel();
            default -> { }
        }

        return true;
    }

    /** A real one, on a tablet or by Bluetooth. */
    private boolean mouse(MotionEvent event) {
        switch (event.getActionMasked()) {
            case MotionEvent.ACTION_DOWN -> {
                pressed = switch (event.getButtonState()) {
                    case MotionEvent.BUTTON_SECONDARY -> Fingers.RIGHT;
                    case MotionEvent.BUTTON_TERTIARY -> MIDDLE;
                    default -> Fingers.LEFT;
                };
                finger(Fingers.DOWN, pressed, event.getX(), event.getY());
            }
            case MotionEvent.ACTION_MOVE -> finger(Fingers.MOVE, 0, event.getX(), event.getY());
            case MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> finger(Fingers.UP, pressed, event.getX(), event.getY());
            default -> { }
        }

        return true;
    }

    @Override
    public boolean onGenericMotionEvent(MotionEvent event) {
        if (hands == null || !event.isFromSource(InputDevice.SOURCE_CLASS_POINTER)) {
            return super.onGenericMotionEvent(event);
        }

        if (event.getActionMasked() == MotionEvent.ACTION_SCROLL) {
            float turned = event.getAxisValue(MotionEvent.AXIS_VSCROLL);
            finger(Fingers.BOTH, turned > 0 ? 4 : 5, event.getX(), event.getY());
        } else if (event.getActionMasked() == MotionEvent.ACTION_HOVER_MOVE) {
            finger(Fingers.MOVE, 0, event.getX(), event.getY());
        }

        return true;
    }

    // Keys

    private void key(boolean down, int name) {
        hands.send(AppStream.KEY, ByteBuffer.allocate(5).put((byte) (down ? 1 : 0)).putInt(name).array());
    }

    /** With what is held, by the bar or by a real keyboard. */
    private void strike(int name, boolean withCtrl, boolean withAlt, boolean withShift) {
        int[] held = {withCtrl ? CONTROL : 0, withAlt ? ALTERNATE : 0, withShift ? SHIFT : 0};

        for (int one : held) {
            if (one != 0) {
                key(true, one);
            }
        }
        key(true, name);
        key(false, name);

        for (int one : held) {
            if (one != 0) {
                key(false, one);
            }
        }

        if (ctrl || alt) {
            ctrl = alt = false;
            hands.changed();
        }
    }

    /** What X11 calls a key that has no letter, or 0. */
    static int name(int code) {
        return switch (code) {
            case KeyEvent.KEYCODE_DEL -> 0xff08;
            case KeyEvent.KEYCODE_TAB -> 0xff09;
            case KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_NUMPAD_ENTER -> 0xff0d;
            case KeyEvent.KEYCODE_ESCAPE -> 0xff1b;
            case KeyEvent.KEYCODE_MOVE_HOME -> 0xff50;
            case KeyEvent.KEYCODE_DPAD_LEFT -> 0xff51;
            case KeyEvent.KEYCODE_DPAD_UP -> 0xff52;
            case KeyEvent.KEYCODE_DPAD_RIGHT -> 0xff53;
            case KeyEvent.KEYCODE_DPAD_DOWN -> 0xff54;
            case KeyEvent.KEYCODE_PAGE_UP -> 0xff55;
            case KeyEvent.KEYCODE_PAGE_DOWN -> 0xff56;
            case KeyEvent.KEYCODE_MOVE_END -> 0xff57;
            case KeyEvent.KEYCODE_INSERT -> 0xff63;
            case KeyEvent.KEYCODE_FORWARD_DEL -> 0xffff;
            default -> code >= KeyEvent.KEYCODE_F1 && code <= KeyEvent.KEYCODE_F12 ? 0xffbe + code - KeyEvent.KEYCODE_F1 : 0;
        };
    }

    /** The same for a letter. Some keyboards write Enter as one. */
    static int letter(int letter) {
        return letter == '\n' ? name(KeyEvent.KEYCODE_ENTER) : letter;
    }

    @Override
    public void press(int code) {
        if (hands != null && name(code) != 0) {
            strike(name(code), ctrl, alt, false);
        }
    }

    @Override
    public void type(String text) {
        if (hands == null || text.isEmpty()) {
            return;
        }

        if (ctrl || alt) { // a shortcut: its letter is a key
            strike(letter(text.codePointAt(0)), ctrl, alt, false);
            text = text.substring(text.offsetByCodePoints(0, 1));
        }

        if (!text.isEmpty()) {
            hands.send(AppStream.WORDS, text.getBytes(StandardCharsets.UTF_8));
        }
    }

    @Override
    public boolean ctrl() {
        return ctrl;
    }

    @Override
    public boolean alt() {
        return alt;
    }

    @Override
    public void toggleCtrl() {
        ctrl = !ctrl;
        hands.changed();
    }

    @Override
    public void toggleAlt() {
        alt = !alt;
        hands.changed();
    }

    void showKeyboard() {
        requestFocus();
        getContext().getSystemService(InputMethodManager.class).showSoftInput(this, 0);
    }

    @Override
    public boolean onKeyDown(int code, KeyEvent event) {
        if (hands == null || event.isSystem()) {
            return super.onKeyDown(code, event);
        }
        boolean withCtrl = event.isCtrlPressed() || ctrl, withAlt = event.isAltPressed() && (event.getMetaState() & KeyEvent.META_ALT_RIGHT_ON) == 0 || alt;

        if (name(code) != 0) {
            strike(name(code), withCtrl, withAlt, event.isShiftPressed());

            return true;
        }
        int letter = event.getUnicodeChar(event.getMetaState() & ~KeyEvent.META_CTRL_MASK & (withAlt ? ~KeyEvent.META_ALT_MASK : ~0));

        if (letter == 0 || (letter & KeyCharacterMap.COMBINING_ACCENT) != 0) {
            return super.onKeyDown(code, event);
        }

        if (withCtrl || withAlt) {
            strike(letter, withCtrl, withAlt, event.isShiftPressed());
        } else {
            type(new String(Character.toChars(letter)));
        }

        return true;
    }

    @Override
    public boolean onCheckIsTextEditor() {
        return true;
    }

    @Override
    public InputConnection onCreateInputConnection(EditorInfo about) {
        return new Typing(this, about, new Typing.Hands() {
            @Override
            public void write(String text) {
                type(text);
            }

            @Override
            public void erase(int letters) {
                for (int i = 0; i < letters; i++) {
                    strike(name(KeyEvent.KEYCODE_DEL), false, false, false);
                }
            }

            @Override
            public void pasted(String text) {
                hands.send(AppStream.PASTED, text.getBytes(StandardCharsets.UTF_8));
            }

            @Override
            public boolean key(KeyEvent event) {
                return event.getAction() == KeyEvent.ACTION_DOWN ? onKeyDown(event.getKeyCode(), event) : onKeyUp(event.getKeyCode(), event);
            }
        });
    }
}
