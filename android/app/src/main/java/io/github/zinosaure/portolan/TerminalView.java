package io.github.zinosaure.portolan;

import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Context;
import android.graphics.Canvas;
import android.graphics.Paint;
import android.graphics.Rect;
import android.graphics.Typeface;
import android.view.ActionMode;
import android.view.GestureDetector;
import android.view.HapticFeedbackConstants;
import android.view.InputDevice;
import android.view.KeyCharacterMap;
import android.view.KeyEvent;
import android.view.Menu;
import android.view.MenuItem;
import android.view.MotionEvent;
import android.view.ScaleGestureDetector;
import android.view.View;
import android.view.accessibility.AccessibilityNodeInfo;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputConnection;
import android.view.inputmethod.InputMethodManager;
import android.widget.OverScroller;

import java.util.function.Consumer;

/** Draws a terminal, and turns fingers and keys into what its programs expect. */
final class TerminalView extends View implements KeyBar.Hands {
    /** As xterm has them, with a darker ground and colours that can be read on it. Then the cube and the greys. */
    private static final int[] COLOURS = new int[256];
    private static final int INK = 0xFFE6F1ED, PAPER = 0xFF0D1614, CHOSEN = 0xFF2F5F55, HANDLE = 0xFFFFB38A;
    private static final float SMALLEST = 7, LARGEST = 28;

    static {
        int[] first = {0xFF24332F, 0xFFE5736B, 0xFF7FC98F, 0xFFE0B565, 0xFF78A9E6, 0xFFC792D6, 0xFF6CC5C1, 0xFFCFDCD7,
                0xFF6B7F78, 0xFFFF9A91, 0xFFA5E3B1, 0xFFF6D28F, 0xFFA3C7F7, 0xFFE0B3EC, 0xFF98E2DE, 0xFFFFFFFF};
        System.arraycopy(first, 0, COLOURS, 0, 16);
        int[] steps = {0, 95, 135, 175, 215, 255};

        for (int i = 0; i < 216; i++) {
            COLOURS[16 + i] = 0xFF000000 | steps[i / 36] << 16 | steps[i / 6 % 6] << 8 | steps[i % 6];
        }

        for (int i = 0; i < 24; i++) {
            COLOURS[232 + i] = 0xFF000000 | (8 + 10 * i) * 0x010101;
        }
    }

    private final Paint letters = new Paint(Paint.ANTI_ALIAS_FLAG | Paint.SUBPIXEL_TEXT_FLAG), ground = new Paint();
    private final GestureDetector gestures;
    private final ScaleGestureDetector pinch;
    private final OverScroller scroller;
    private Screen screen;
    private Consumer<String> typed = text -> { }, several = this::insert, kept = text -> { }; // several: lines that are pasted together
    private Runnable sized = () -> { }, keysUsed = () -> { };
    private float size, across, down, base; // of a cell, and where the letters stand in it
    private int scrolled; // lines above the screen
    private float rest; // of a move shorter than a line
    private boolean ctrl, alt; // for the next key only
    private ActionMode menu;
    private boolean choosing; // a finger is moving the end of what is selected
    private float fingerX, fingerY, lift; // lift: how far above the finger the end is, when a handle is held
    private final Runnable further = this::further; // while that finger stays at an edge
    private int[] from, to; // row and column, the second left out
    private boolean pinched;

    TerminalView(Context context) {
        super(context);
        setFocusableInTouchMode(true);
        setBackgroundColor(PAPER);
        scroller = new OverScroller(context);
        size = context.getSharedPreferences("terminal", Context.MODE_PRIVATE).getFloat("size", 12.5f);
        measureCell();
        gestures = new GestureDetector(context, new Touch());
        pinch = new ScaleGestureDetector(context, new ScaleGestureDetector.SimpleOnScaleGestureListener() {
            @Override
            public boolean onScale(ScaleGestureDetector by) {
                pinched = true;
                size = Math.max(SMALLEST, Math.min(LARGEST, size * by.getScaleFactor()));
                measureCell();
                fit();
                invalidate();

                return true;
            }

            @Override
            public void onScaleEnd(ScaleGestureDetector by) {
                context.getSharedPreferences("terminal", Context.MODE_PRIVATE).edit().putFloat("size", size).apply();
            }
        });
    }

    private void measureCell() {
        letters.setTypeface(Typeface.MONOSPACE);
        letters.setTextSize(size * getResources().getDisplayMetrics().density);
        Paint.FontMetrics metrics = letters.getFontMetrics();
        across = letters.measureText("M");
        down = (float) Math.ceil(metrics.descent - metrics.ascent);
        base = -metrics.ascent;
    }

    /** Sized is called when the screen has another number of lines or columns, for the server to know. */
    void show(Screen screen, Consumer<String> typed, Runnable sized, Runnable keysUsed) {
        this.screen = screen;
        this.typed = typed;
        this.sized = sized;
        this.keysUsed = keysUsed;
        fit();
        invalidate();
    }

    /** Who is asked about several lines: a mistake there is more than a typo. */
    void whenSeveral(Consumer<String> ask) {
        several = ask;
    }

    /** Who keeps what was chosen, to use it again. */
    void whenKept(Consumer<String> keep) {
        kept = keep;
    }

    int columns() {
        return Math.max(2, (int) ((getWidth() - getPaddingLeft() - getPaddingRight()) / across));
    }

    int lines() {
        return Math.max(1, (int) ((getHeight() - getPaddingTop() - getPaddingBottom()) / down));
    }

    private void fit() {
        if (screen == null || getWidth() == 0 || columns() == screen.width && lines() == screen.height) {
            return;
        }
        unselect();
        screen.resize(columns(), lines());
        scrolled = Math.min(scrolled, screen.history.size());
        sized.run();
    }

    @Override
    protected void onSizeChanged(int width, int height, int oldWidth, int oldHeight) {
        super.onSizeChanged(width, height, oldWidth, oldHeight);
        fit();
    }

    /** Something was written: added is how many lines went up since. What is being read stays where it is. */
    void changed(int added) {
        if (scrolled > 0 && screen != null) {
            scrolled = Math.min(screen.history.size(), scrolled + added);
        }

        if (from != null && added > 0) {
            from[0] -= added;
            to[0] -= added;
        }
        invalidate();
    }

    /** Another view may have given it another size. */
    void again() {
        fit();
        invalidate();
    }

    void toBottom() {
        scrolled = 0;
        invalidate();
    }

    // Drawing

    private int colour(int value, int otherwise) {
        return value == Screen.DEFAULT ? otherwise : (value & Screen.WIDE) != 0 ? 0xFF000000 | value & 0xFFFFFF : COLOURS[value];
    }

    @Override
    protected void onDraw(Canvas canvas) {
        super.onDraw(canvas);

        if (screen == null) {
            return;
        }
        boolean dark = !screen.reversed;
        int ink = dark ? INK : PAPER, paper = dark ? PAPER : INK;

        if (!dark) {
            canvas.drawColor(paper);
        }
        canvas.translate(getPaddingLeft(), getPaddingTop());

        for (int i = 0; i < screen.height; i++) {
            int row = i - scrolled;

            if (row >= -screen.history.size()) {
                draw(canvas, screen.row(row), row, i * down, ink, paper);
            }
        }

        drawHandles(canvas);

        if (screen.cursor && scrolled == 0) {
            float x = screen.x * across, y = screen.y * down;
            ground.setColor(ink);
            ground.setStyle(isFocused() ? Paint.Style.FILL : Paint.Style.STROKE);
            float thin = Math.max(2, across / 6);

            if (screen.shape == 3 || screen.shape == 4) {
                canvas.drawRect(x, y + down - thin, x + across, y + down, ground);
            } else if (screen.shape >= 5) {
                canvas.drawRect(x, y, x + thin, y + down, ground);
            } else {
                canvas.drawRect(x, y, x + across, y + down, ground);
                Screen.Row row = screen.row(screen.y);

                if (isFocused() && row.text[screen.x] > 0) {
                    letters.setColor(paper);
                    canvas.drawText(row.text(screen.x, screen.x + 1), x, y + base, letters);
                }
            }
            ground.setStyle(Paint.Style.FILL);
        }
    }

    private boolean chosen(int row, int column) {
        if (from == null) {
            return false;
        }
        int[] first = first(), last = last();

        return (row > first[0] || row == first[0] && column >= first[1]) && (row < last[0] || row == last[0] && column < last[1]);
    }

    private int[] first() {
        return from[0] < to[0] || from[0] == to[0] && from[1] <= to[1] ? from : to;
    }

    private int[] last() {
        return first() == from ? to : from;
    }

    private void draw(Canvas canvas, Screen.Row row, int number, float y, int ink, int paper) {
        for (int i = 0; i < Math.min(row.text.length, screen.width); ) {
            long look = row.look[i];
            boolean selected = chosen(number, i);
            int end = i + 1;

            while (end < Math.min(row.text.length, screen.width) && row.look[end] == look && chosen(number, end) == selected) {
                end++;
            }
            int front = colour(Screen.ink(look), ink), behind = colour(Screen.paper(look), paper);

            if ((look & Screen.BOLD) != 0 && Screen.ink(look) < 8) {
                front = COLOURS[Screen.ink(look) + 8];
            }

            if ((look & Screen.INVERSE) != 0) {
                int kept = front;
                front = behind;
                behind = kept;
            }

            if (selected) {
                behind = CHOSEN;
                front = INK;
            }

            if ((look & Screen.DIM) != 0) {
                front = front & 0xFFFFFF | 0xA0000000;
            }

            if (behind != paper) {
                ground.setColor(behind);
                canvas.drawRect(i * across, y, end * across + 0.5f, y + down, ground);
            }

            if ((look & Screen.HIDDEN) == 0) {
                letters.setColor(front);
                letters.setFakeBoldText((look & Screen.BOLD) != 0);
                letters.setTextSkewX((look & Screen.ITALIC) != 0 ? -0.2f : 0);
                letters(canvas, row, i, end, y + base);

                if ((look & (Screen.UNDERLINE | Screen.STRUCK)) != 0) {
                    ground.setColor(front);
                    float line = (look & Screen.UNDERLINE) != 0 ? y + base + down / 12 : y + base - down / 4;
                    canvas.drawRect(i * across, line, end * across, line + Math.max(1, down / 18), ground);
                }
            }
            i = end;
        }
        letters.setFakeBoldText(false);
        letters.setTextSkewX(0);
    }

    /** Plain letters together, the others one by one: a font may give them another width than the cell. */
    private void letters(Canvas canvas, Screen.Row row, int from, int to, float y) {
        for (int i = from; i < to; ) {
            int start = i;

            while (i < to && row.text[i] < 0x7F && row.text[i] != Screen.CONTINUED && (row.marks == null || row.marks[i] == null)) {
                i++;
            }

            if (i > start) {
                String text = row.text(start, i);

                if (!text.isBlank()) {
                    canvas.drawText(text, start * across, y, letters);
                }
                continue;
            }

            if (row.text[i] != Screen.CONTINUED) {
                String text = row.text(i, i + 1);
                float room = across * (i + 1 < row.text.length && row.text[i + 1] == Screen.CONTINUED ? 2 : 1), wide = letters.measureText(text);
                // Lines and blocks have to touch their neighbours, whatever the font.
                boolean stretched = row.text[i] >= 0x2500 && row.text[i] <= 0x259F;

                if (wide > room * 1.02f || stretched && wide > 0 && Math.abs(wide - room) > 0.5f) {
                    canvas.save();
                    canvas.translate(i * across, 0);
                    canvas.scale(room / wide, 1);
                    canvas.drawText(text, 0, y, letters);
                    canvas.restore();
                } else {
                    canvas.drawText(text, i * across + (room - wide) / 2, y, letters);
                }
            }
            i++;
        }
    }

    // Fingers

    @Override
    public boolean onTouchEvent(MotionEvent event) {
        if (screen == null) {
            return false;
        }

        if (event.getActionMasked() == MotionEvent.ACTION_DOWN) {
            pinched = false;
        }
        pinch.onTouchEvent(event);

        if (event.getActionMasked() == MotionEvent.ACTION_DOWN && from != null && grab(event.getX(), event.getY())) {
            return true;
        }

        if (choosing) {
            if (event.getActionMasked() == MotionEvent.ACTION_MOVE) {
                fingerX = event.getX();
                fingerY = event.getY();
                follow();
                further();
            } else if (event.getActionMasked() == MotionEvent.ACTION_UP || event.getActionMasked() == MotionEvent.ACTION_CANCEL) {
                choosing = false;
                removeCallbacks(further);
                invalidate(); // with the handles
                showMenu();
            }

            return true;
        }

        if (!pinched) {
            gestures.onTouchEvent(event);
        }

        return true;
    }

    /** The end that moves goes with the finger. */
    private void follow() {
        int[] first = from;
        to = place(fingerX, fingerY - lift);

        if (to[0] > first[0] || to[0] == first[0] && to[1] >= first[1]) {
            to[1]++;
        }
        invalidate();
    }

    /** At the top or at the bottom, the lines go by under the finger. */
    private void further() {
        removeCallbacks(further);
        int way = fingerY < 1.5f * down ? 1 : fingerY > getHeight() - 1.5f * down ? -1 : 0;

        if (!choosing || way == 0 || screen.whole() || scrolled + way < 0 || scrolled + way > screen.history.size()) {
            return;
        }
        scrolled += way;
        follow();
        postDelayed(further, 60);
    }

    /** One of the two handles, to change what is selected after the finger has left. */
    private boolean grab(float x, float y) {
        float reach = 26 * getResources().getDisplayMetrics().density;
        int[] first = first(), last = last();

        for (int[] end : new int[][]{last, first}) {
            float[] handle = handle(end);

            if (Math.hypot(x - handle[0], y - handle[1]) < reach) {
                from = end == last ? first : last;
                to = end;
                choosing = true;
                fingerX = x;
                fingerY = y;
                lift = y - (getPaddingTop() + (end[0] + scrolled + 0.5f) * down); // the handle hangs below its letter
                ActionMode open = menu;
                menu = null; // it closes, what is selected stays

                if (open != null) {
                    open.finish();
                }

                return true;
            }
        }

        return false;
    }

    /** Where the handle of an end is, in the view. */
    private float[] handle(int[] end) {
        float round = 9 * getResources().getDisplayMetrics().density;

        return new float[]{getPaddingLeft() + end[1] * across, getPaddingTop() + (end[0] + scrolled + 1) * down + round};
    }

    private void drawHandles(Canvas canvas) {
        if (from == null || choosing) {
            return;
        }
        float round = 9 * getResources().getDisplayMetrics().density;
        ground.setColor(HANDLE);

        for (int[] end : new int[][]{first(), last()}) {
            float[] at = handle(end);
            at[0] -= getPaddingLeft(); // the canvas is moved already
            at[1] -= getPaddingTop();
            canvas.drawCircle(at[0], at[1], round, ground);
            canvas.drawRect(at[0] - 1.5f, at[1] - round - down, at[0] + 1.5f, at[1], ground);
        }
    }

    /** Row and column under a point. */
    private int[] place(float x, float y) {
        int column = (int) ((x - getPaddingLeft()) / across), row = (int) Math.floor((y - getPaddingTop()) / down);

        return new int[]{Math.max(0, Math.min(screen.height - 1, row)) - scrolled, Math.max(0, Math.min(screen.width - 1, column))};
    }

    /** What moves on a whole screen is the program: with its wheel if it has one, else with the arrows. */
    private void scroll(int lines, float x, float y) {
        if (lines == 0) {
            return;
        }

        if (screen.mouse != 0) {
            for (int i = 0; i < Math.abs(lines); i++) {
                tell(lines > 0 ? 64 : 65, true, x, y);
            }
        } else if (screen.whole()) {
            for (int i = 0; i < Math.abs(lines); i++) {
                typed.accept(arrow(lines > 0 ? 'A' : 'B', false, false, false));
            }
        } else {
            scrolled = Math.max(0, Math.min(screen.history.size(), scrolled + lines));
            invalidate();
        }
    }

    private void tell(int button, boolean pressed, float x, float y) {
        int[] at = place(x, y);
        int column = at[1] + 1, row = at[0] + scrolled + 1;

        if (screen.precise) {
            typed.accept("\u001b[<" + button + ";" + column + ";" + row + (pressed ? "M" : "m"));
        } else if (column < 95 && row < 95) { // beyond, these bytes would no longer be plain letters
            typed.accept("\u001b[M" + (char) (32 + (pressed ? button : 3)) + (char) (32 + column) + (char) (32 + row));
        }
    }

    private final class Touch extends GestureDetector.SimpleOnGestureListener {
        @Override
        public boolean onDown(MotionEvent event) {
            scroller.forceFinished(true);
            rest = 0;

            return true;
        }

        @Override
        public boolean onScroll(MotionEvent first, MotionEvent now, float dx, float dy) {
            rest -= dy;
            int lines = (int) (rest / down);
            rest -= lines * down;
            scroll(lines, now.getX(), now.getY());

            return true;
        }

        @Override
        public boolean onFling(MotionEvent first, MotionEvent now, float vx, float vy) {
            if (screen.mouse == 0 && !screen.whole()) {
                scroller.fling(0, (int) (scrolled * down), 0, (int) vy, 0, 0, 0, (int) (screen.history.size() * down));
                postInvalidateOnAnimation();
            }

            return true;
        }

        @Override
        public boolean onSingleTapUp(MotionEvent event) {
            if (from != null) {
                unselect();

                return true;
            }

            if (screen.mouse != 0 && scrolled == 0) {
                tell(0, true, event.getX(), event.getY());
                tell(0, false, event.getX(), event.getY());
            }
            showKeyboard();

            return true;
        }

        @Override
        public void onLongPress(MotionEvent event) {
            int[] at = place(event.getX(), event.getY());
            Screen.Row row = screen.row(at[0]);
            int start = at[1], end = at[1];

            // The word under the finger, which is often a path.
            while (start > 0 && solid(row, start - 1)) {
                start--;
            }

            while (end < screen.width && solid(row, end)) {
                end++;
            }
            from = new int[]{at[0], Math.min(start, at[1])};
            to = new int[]{at[0], Math.max(end, at[1] + 1)};
            choosing = true;
            fingerX = event.getX();
            fingerY = event.getY();
            lift = 0;
            performHapticFeedback(HapticFeedbackConstants.LONG_PRESS);
            invalidate();
        }

        private boolean solid(Screen.Row row, int i) {
            return row.text[i] == Screen.CONTINUED || row.text[i] > ' ' && "\"'`()[]{}<>|;,".indexOf(row.text[i]) < 0;
        }
    }

    @Override
    public void computeScroll() {
        if (screen != null && scroller.computeScrollOffset()) {
            scrolled = Math.max(0, Math.min(screen.history.size(), (int) (scroller.getCurrY() / down)));
            postInvalidateOnAnimation();
        }
    }

    // Copying

    private void unselect() {
        from = to = null;

        if (menu != null) {
            ActionMode one = menu;
            menu = null;
            one.finish();
        }
        invalidate();
    }

    private void showMenu() {
        menu = startActionMode(new ActionMode.Callback2() {
            @Override
            public boolean onCreateActionMode(ActionMode mode, Menu items) {
                items.add(0, 1, 0, android.R.string.copy);
                items.add(0, 2, 1, android.R.string.paste);
                items.add(0, 3, 2, android.R.string.selectAll);
                items.add(0, 4, 3, R.string.command_keep);

                return true;
            }

            @Override
            public boolean onPrepareActionMode(ActionMode mode, Menu items) {
                return false;
            }

            @Override
            public boolean onActionItemClicked(ActionMode mode, MenuItem item) {
                switch (item.getItemId()) {
                    case 1 -> {
                        copy(chosen());
                        unselect();
                    }
                    case 4 -> {
                        String text = chosen();
                        unselect();
                        kept.accept(text);
                    }
                    case 2 -> {
                        unselect();
                        paste();
                    }
                    default -> {
                        from = new int[]{-screen.history.size(), 0};
                        to = new int[]{screen.height - 1, screen.width};
                        invalidate();
                    }
                }

                return true;
            }

            @Override
            public void onDestroyActionMode(ActionMode mode) {
                if (menu != null) {
                    menu = null;
                    unselect();
                }
            }

            @Override
            public void onGetContentRect(ActionMode mode, View view, Rect out) {
                int top = (int) ((first()[0] + scrolled) * down), bottom = (int) ((last()[0] + scrolled + 1) * down);
                out.set(0, Math.max(0, top), getWidth(), Math.min(getHeight(), bottom));
            }
        }, ActionMode.TYPE_FLOATING);
    }

    private String chosen() {
        return screen.text(first()[0], first()[1], last()[0], last()[1]);
    }

    private void copy(String text) {
        getContext().getSystemService(ClipboardManager.class).setPrimaryClip(ClipData.newPlainText("", text));
    }

    /** All that was said since the beginning, as far as it is remembered. */
    void copyAll() {
        copy(clean(screen.text(-screen.history.size(), 0, screen.height - 1, screen.width)));
    }

    /** What was copied anywhere on the phone. */
    void paste() {
        ClipData clip = getContext().getSystemService(ClipboardManager.class).getPrimaryClip();

        if (clip == null || clip.getItemCount() == 0 || screen == null) {
            return;
        }
        pasted(String.valueOf(clip.getItemAt(0).coerceToText(getContext())));
    }

    private void pasted(String text) {
        String clean = clean(text);

        if (clean.indexOf('\n') < 0) {
            insert(clean);
        } else {
            several.accept(clean);
        }
    }

    /** Lines end with \n and the last one has no end. Nothing hidden in it may end the brackets, nor give orders to the terminal. */
    static String clean(String text) {
        return text.replace("\r\n", "\n").replace('\r', '\n').replaceAll("[\\p{Cntrl}&&[^\n\t]]", "").replaceFirst("\n+$", "");
    }

    /** Whether several lines can be put on the prompt without being run: the program says so, and all shells of today do. */
    boolean holdsLines() {
        return screen.brackets;
    }

    /** As typed, but told apart when the program asked for it: several lines then wait on the prompt. */
    void insert(String text) {
        String lines = text.replace('\n', '\r');
        toBottom();
        typed.accept(screen.brackets ? "\u001b[200~" + lines + "\u001b[201~" : lines);
    }

    /** The shell then runs them in their order, each once the one before has ended. */
    void insertAndRun(String text) {
        insert(text);
        typed.accept("\r");
    }

    // Keys

    void showKeyboard() {
        requestFocus();
        getContext().getSystemService(InputMethodManager.class).showSoftInput(this, 0);
    }

    void hideKeyboard() {
        getContext().getSystemService(InputMethodManager.class).hideSoftInputFromWindow(getWindowToken(), 0);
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
        keysUsed.run();
    }

    @Override
    public void toggleAlt() {
        alt = !alt;
        keysUsed.run();
    }

    /** One of the special keys: see key(). */
    @Override
    public void press(int code) {
        String text = key(code, ctrl, alt, false);

        if (text != null) {
            send(text);
        }
    }

    void send(String text) {
        toBottom();
        typed.accept(text);

        if (ctrl || alt) {
            ctrl = alt = false;
            keysUsed.run();
        }
    }

    /** Letters, with the keys held for them. */
    @Override
    public void type(String text) {
        StringBuilder out = new StringBuilder();
        text.codePoints().forEach(c -> {
            if (alt) {
                out.append('\u001b');
            }
            out.appendCodePoint(ctrl ? controlled(c) : c == '\n' ? '\r' : c);
        });
        send(out.toString());
    }

    private static int controlled(int c) {
        if (c >= 'a' && c <= 'z') {
            return c - 'a' + 1;
        }

        if (c >= '@' && c <= '_') {
            return c - '@';
        }

        return switch (c) {
            case ' ', '2' -> 0;
            case '3' -> 27;
            case '4' -> 28;
            case '5' -> 29;
            case '6' -> 30;
            case '7', '/' -> 31;
            case '8', '?' -> 127;
            default -> c;
        };
    }

    private String arrow(char letter, boolean ctrl, boolean alt, boolean shift) {
        int held = 1 + (shift ? 1 : 0) + (alt ? 2 : 0) + (ctrl ? 4 : 0);

        return held > 1 ? "\u001b[1;" + held + letter : (screen.arrows ? "\u001bO" : "\u001b[") + letter;
    }

    private static String numbered(int number, int held) {
        return "\u001b[" + number + (held > 1 ? ";" + held : "") + "~";
    }

    /** What an xterm sends for a key that has no letter, or null. */
    private String key(int code, boolean ctrl, boolean alt, boolean shift) {
        int held = 1 + (shift ? 1 : 0) + (alt ? 2 : 0) + (ctrl ? 4 : 0);

        return switch (code) {
            case KeyEvent.KEYCODE_DPAD_UP -> arrow('A', ctrl, alt, shift);
            case KeyEvent.KEYCODE_DPAD_DOWN -> arrow('B', ctrl, alt, shift);
            case KeyEvent.KEYCODE_DPAD_RIGHT -> arrow('C', ctrl, alt, shift);
            case KeyEvent.KEYCODE_DPAD_LEFT -> arrow('D', ctrl, alt, shift);
            case KeyEvent.KEYCODE_MOVE_HOME -> arrow('H', ctrl, alt, shift);
            case KeyEvent.KEYCODE_MOVE_END -> arrow('F', ctrl, alt, shift);
            case KeyEvent.KEYCODE_INSERT -> numbered(2, held);
            case KeyEvent.KEYCODE_FORWARD_DEL -> numbered(3, held);
            case KeyEvent.KEYCODE_PAGE_UP -> numbered(5, held);
            case KeyEvent.KEYCODE_PAGE_DOWN -> numbered(6, held);
            case KeyEvent.KEYCODE_ESCAPE -> "\u001b";
            case KeyEvent.KEYCODE_TAB -> shift ? "\u001b[Z" : "\t";
            case KeyEvent.KEYCODE_DEL -> (alt ? "\u001b" : "") + (ctrl ? "\b" : "\u007f");
            case KeyEvent.KEYCODE_ENTER, KeyEvent.KEYCODE_NUMPAD_ENTER -> alt ? "\u001b\r" : "\r";
            case KeyEvent.KEYCODE_F1, KeyEvent.KEYCODE_F2, KeyEvent.KEYCODE_F3, KeyEvent.KEYCODE_F4 -> {
                char letter = (char) ('P' + code - KeyEvent.KEYCODE_F1);
                yield held > 1 ? "\u001b[1;" + held + letter : "\u001bO" + letter;
            }
            case KeyEvent.KEYCODE_F5 -> numbered(15, held);
            case KeyEvent.KEYCODE_F6, KeyEvent.KEYCODE_F7, KeyEvent.KEYCODE_F8, KeyEvent.KEYCODE_F9, KeyEvent.KEYCODE_F10 -> numbered(17 + code - KeyEvent.KEYCODE_F6, held);
            case KeyEvent.KEYCODE_F11, KeyEvent.KEYCODE_F12 -> numbered(23 + code - KeyEvent.KEYCODE_F11, held);
            default -> null;
        };
    }

    @Override
    public boolean onKeyDown(int code, KeyEvent event) {
        if (screen == null || event.isSystem()) {
            return super.onKeyDown(code, event);
        }
        boolean withCtrl = event.isCtrlPressed() || ctrl, withAlt = event.isAltPressed() && (event.getMetaState() & KeyEvent.META_ALT_RIGHT_ON) == 0 || alt;

        if (event.isShiftPressed() && (code == KeyEvent.KEYCODE_PAGE_UP || code == KeyEvent.KEYCODE_PAGE_DOWN) && !screen.whole()) {
            scroll(code == KeyEvent.KEYCODE_PAGE_UP ? screen.height - 1 : 1 - screen.height, 0, 0);

            return true;
        }

        if (event.isCtrlPressed() && event.isShiftPressed() && code == KeyEvent.KEYCODE_V) {
            paste();

            return true;
        }
        String text = key(code, withCtrl, withAlt, event.isShiftPressed());

        if (text != null) {
            send(text);

            return true;
        }
        int letter = event.getUnicodeChar(event.getMetaState() & ~KeyEvent.META_CTRL_MASK & (withAlt ? ~KeyEvent.META_ALT_MASK : ~0));

        if (letter == 0 || (letter & KeyCharacterMap.COMBINING_ACCENT) != 0) {
            return super.onKeyDown(code, event);
        }
        ctrl = withCtrl;
        alt = withAlt;
        type(new String(Character.toChars(letter)));

        return true;
    }

    @Override
    public boolean onGenericMotionEvent(MotionEvent event) {
        if (screen != null && event.isFromSource(InputDevice.SOURCE_CLASS_POINTER) && event.getActionMasked() == MotionEvent.ACTION_SCROLL) {
            scroll(Math.round(3 * event.getAxisValue(MotionEvent.AXIS_VSCROLL)), event.getX(), event.getY());

            return true;
        }

        return super.onGenericMotionEvent(event);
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
                send("\u007f".repeat(letters));
            }

            @Override
            public void pasted(String text) {
                TerminalView.this.pasted(text);
            }

            @Override
            public boolean key(KeyEvent event) {
                return event.getAction() == KeyEvent.ACTION_DOWN ? onKeyDown(event.getKeyCode(), event) : onKeyUp(event.getKeyCode(), event);
            }
        });
    }

    /** What is shown, for those who listen to it. */
    @Override
    public void onInitializeAccessibilityNodeInfo(AccessibilityNodeInfo info) {
        super.onInitializeAccessibilityNodeInfo(info);

        if (screen != null) {
            info.setText(screen.text().stripTrailing());
        }
    }

    @Override
    protected void onFocusChanged(boolean gained, int direction, Rect previous) {
        super.onFocusChanged(gained, direction, previous);

        if (screen != null && screen.focus) {
            typed.accept(gained ? "\u001b[I" : "\u001b[O");
        }
        invalidate();
    }
}
