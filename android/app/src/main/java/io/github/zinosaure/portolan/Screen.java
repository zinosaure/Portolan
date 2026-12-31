package io.github.zinosaure.portolan;

import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;

/**
 * What a terminal shows, worked out from what the programs send: an xterm with 256 colours, as far as the programs of a server use one.
 * Nothing of Android in here, so that it is tested by itself. One thread at a time.
 */
final class Screen {
    /** What it answers or announces to the other side. */
    interface Host {
        void reply(String text);

        void title(String title);

        void bell();
    }

    /** The look of a cell, in one number: two colours of 25 bits, then the flags. A colour is a rank, or true colours when WIDE is set. */
    static final int WIDE = 1 << 24, DEFAULT = 256;
    static final long BOLD = 1L << 50, DIM = 1L << 51, ITALIC = 1L << 52, UNDERLINE = 1L << 53, INVERSE = 1L << 54, HIDDEN = 1L << 55, STRUCK = 1L << 56;
    static final long PLAIN = DEFAULT | (long) DEFAULT << 25;
    private static final long INK = (1L << 25) - 1;

    static final int CONTINUED = -1; // the second half of a wide character
    private static final int HISTORY = 5000, MOST_PARAMETERS = 32, MOST_TEXT = 4096;

    static int ink(long look) {
        return (int) (look & INK);
    }

    static int paper(long look) {
        return (int) (look >> 25 & INK);
    }

    /** One line. Wrapped when it goes on below, which matters to copy it and to give it another width. */
    static final class Row {
        int[] text;
        long[] look;
        String[] marks; // the accents that stand on a cell, when there are some
        boolean wrapped;

        Row(int width, long blank) {
            text = new int[width];
            look = new long[width];
            Arrays.fill(look, blank);
        }

        void clear(int from, int to, long blank) {
            for (int i = Math.max(0, from); i < Math.min(to, text.length); i++) {
                text[i] = 0;
                look[i] = blank;

                if (marks != null) {
                    marks[i] = null;
                }
            }
        }

        /** Room for n more at this place, or n less: what is pushed out is lost. */
        void shift(int at, int n, long blank) {
            int width = text.length;

            if (n > 0) {
                n = Math.min(n, width - at);
                System.arraycopy(text, at, text, at + n, width - at - n);
                System.arraycopy(look, at, look, at + n, width - at - n);

                if (marks != null) {
                    System.arraycopy(marks, at, marks, at + n, width - at - n);
                }
                clear(at, at + n, blank);
            } else {
                n = Math.min(-n, width - at);
                System.arraycopy(text, at + n, text, at, width - at - n);
                System.arraycopy(look, at + n, look, at, width - at - n);

                if (marks != null) {
                    System.arraycopy(marks, at + n, marks, at, width - at - n);
                }
                clear(width - n, width, blank);
            }
        }

        /** After the last thing written. */
        int end() {
            int end = text.length;

            while (end > 0 && text[end - 1] == 0) {
                end--;
            }

            return end;
        }

        String text(int from, int to) {
            StringBuilder out = new StringBuilder();

            for (int i = Math.max(0, from); i < Math.min(to, text.length); i++) {
                if (text[i] == CONTINUED) {
                    continue;
                }
                out.appendCodePoint(text[i] == 0 ? ' ' : text[i]);

                if (marks != null && marks[i] != null) {
                    out.append(marks[i]);
                }
            }

            return out.toString();
        }
    }

    private static final class Saved {
        int x, y, set;
        long look = PLAIN;
        boolean origin, full;
        final boolean[] drawing = new boolean[4];
    }

    private final Host host;
    int width, height, x, y;
    boolean cursor = true, arrows, keypad, brackets, focus, reversed; // arrows: they send another code. Brackets: around what is pasted
    int mouse; // 0, or the mode a program asked for: 1000 for the taps, 1002 and 1003 for the moves
    boolean precise; // the later way to tell where the mouse is
    int shape = 1; // of the cursor
    final List<Row> history = new ArrayList<>();

    private Row[] main, other; // other: for the programs that take the whole screen
    private Row[] rows;
    private int top, bottom; // what scrolls, bottom left out
    private boolean full; // the last column was just filled: the next letter goes below
    private boolean wrap = true, insert, origin;
    private long look = PLAIN;
    private int set; // the letters in use, among four
    private final boolean[] drawing = new boolean[4]; // those that draw lines and corners
    private boolean[] tabs;
    private Saved mainSaved = new Saved(), otherSaved = new Saved();
    private int last = ' ';

    // Reading
    private enum At {TEXT, ESCAPE, SHORT, CSI, STRING, STRING_END}

    private At at = At.TEXT;
    private final int[] parameters = new int[MOST_PARAMETERS];
    private final boolean[] joined = new boolean[MOST_PARAMETERS]; // after a colon rather than a semicolon
    private int count;
    private char prefix, middle, kind;
    private final StringBuilder string = new StringBuilder();
    private int rune, more; // a letter on several bytes

    Screen(int width, int height, Host host) {
        this.host = host;
        this.width = Math.max(2, width);
        this.height = Math.max(1, height);
        main = blank();
        other = blank();
        rows = main;
        bottom = this.height;
        tabs = everyEighth(this.width);
    }

    private Row[] blank() {
        Row[] all = new Row[height];

        for (int i = 0; i < height; i++) {
            all[i] = new Row(width, PLAIN);
        }

        return all;
    }

    private static boolean[] everyEighth(int width) {
        boolean[] tabs = new boolean[width];

        for (int i = 8; i < width; i += 8) {
            tabs[i] = true;
        }

        return tabs;
    }

    /** From the top of the screen. Negative ones are what went by. */
    Row row(int i) {
        return i >= 0 ? rows[i] : history.get(history.size() + i);
    }

    /** Whether a program has the whole screen: nothing of it goes to the history. */
    boolean whole() {
        return rows == other;
    }

    String text() {
        StringBuilder out = new StringBuilder();

        for (Row row : rows) {
            out.append(row.text(0, row.end())).append('\n');
        }

        return out.toString();
    }

    /** What stands between two places, the second left out, as one would copy it. */
    String text(int fromRow, int fromColumn, int toRow, int toColumn) {
        StringBuilder out = new StringBuilder();

        for (int i = Math.max(-history.size(), fromRow); i <= Math.min(height - 1, toRow); i++) {
            Row row = row(i);
            int from = i == fromRow ? fromColumn : 0, to = Math.min(i == toRow ? toColumn : width, row.end());
            out.append(row.text(from, to));

            if (i < toRow && !row.wrapped) {
                out.append('\n');
            }
        }

        return out.toString();
    }

    // Another size

    void resize(int newWidth, int newHeight) {
        newWidth = Math.max(2, newWidth);
        newHeight = Math.max(1, newHeight);

        if (newWidth == width && newHeight == height) {
            return;
        }
        boolean whole = whole();
        int keptX = x, keptY = y;

        if (whole) { // the main one is behind: its cursor was put aside
            x = mainSaved.x;
            y = Math.min(mainSaved.y, height - 1);
        }
        refold(newWidth, newHeight);

        if (whole) {
            mainSaved.x = x;
            mainSaved.y = y;
            x = Math.min(keptX, newWidth - 1);
            y = Math.min(keptY, newHeight - 1);
        }
        // Programs draw this one again by themselves.
        Row[] before = other;
        width = newWidth;
        height = newHeight;
        other = blank();

        for (int i = 0; i < Math.min(before.length, height); i++) {
            int same = Math.min(before[i].text.length, width);
            System.arraycopy(before[i].text, 0, other[i].text, 0, same);
            System.arraycopy(before[i].look, 0, other[i].look, 0, same);
        }
        rows = whole ? other : main;
        top = 0;
        bottom = height;
        tabs = everyEighth(width);
        full = false;
    }

    /** The lines that were too long are put together again, then cut for the new width. */
    private void refold(int newWidth, int newHeight) {
        List<Row> all = new ArrayList<>(history);
        int cursorRow = history.size() + y, cursorColumn = x;
        int used = cursorRow + 1;
        all.addAll(Arrays.asList(main));

        for (int i = all.size(); i > used; i--) {
            if (all.get(i - 1).end() > 0) {
                used = i;
                break;
            }
        }
        List<Row> folded = new ArrayList<>();
        int newRow = 0, newColumn = 0;

        for (int i = 0; i < used; ) {
            int first = i;

            do { // one line, as the program wrote it
                i++;
            } while (all.get(i - 1).wrapped && i < used);
            Row into = new Row(newWidth, PLAIN);
            folded.add(into);
            int column = 0;

            for (int j = first; j < i; j++) {
                Row row = all.get(j);
                int length = row.wrapped ? row.text.length : row.end();

                if (row.wrapped && j + 1 < i && row.text[length - 1] == 0 && all.get(j + 1).text[1] == CONTINUED) {
                    length--; // left empty for want of room for a wide character
                }

                for (int k = 0; k < length || j == cursorRow && k <= cursorColumn; k++) {
                    boolean wide = k + 1 < row.text.length && row.text[k + 1] == CONTINUED;

                    if (column + (wide ? 2 : 1) > newWidth && k < length) {
                        into.wrapped = true;
                        into = new Row(newWidth, PLAIN);
                        folded.add(into);
                        column = 0;
                    }

                    if (j == cursorRow && k == cursorColumn) {
                        newRow = folded.size() - 1;
                        newColumn = Math.min(column, newWidth - 1);
                    }

                    if (column >= newWidth) { // blanks before the cursor
                        continue;
                    }
                    into.text[column] = row.text[k];
                    into.look[column] = row.look[k];

                    if (row.marks != null && row.marks[k] != null) {
                        into.marks = into.marks == null ? new String[newWidth] : into.marks;
                        into.marks[column] = row.marks[k];
                    }
                    column++;
                }
            }
        }
        int above = Math.min(Math.max(0, folded.size() - newHeight), newRow); // the cursor stays in sight
        history.clear();
        history.addAll(folded.subList(Math.max(0, above - HISTORY), above));
        main = new Row[newHeight];

        for (int i = 0; i < newHeight; i++) {
            main[i] = above + i < folded.size() ? folded.get(above + i) : new Row(newWidth, PLAIN);
        }
        x = newColumn;
        y = Math.min(newRow - above, newHeight - 1);
    }

    // Reading what comes

    void write(byte[] bytes, int from, int length) {
        for (int i = from; i < from + length; i++) {
            int b = bytes[i] & 255;

            if (more > 0 && (b & 0xC0) == 0x80) {
                rune = rune << 6 | b & 63;

                if (--more == 0) {
                    read(rune);
                }
                continue;
            }

            if (more > 0) { // cut short
                more = 0;
                read(0xFFFD);
            }

            if (b < 0x80) {
                read(b);
            } else if (b >= 0xC2 && b < 0xF5) {
                more = b < 0xE0 ? 1 : b < 0xF0 ? 2 : 3;
                rune = b & (0x3F >> more);
            } else {
                read(0xFFFD);
            }
        }
    }

    void write(String text) {
        byte[] bytes = text.getBytes(StandardCharsets.UTF_8);
        write(bytes, 0, bytes.length);
    }

    private void read(int c) {
        if (at == At.STRING || at == At.STRING_END) {
            string(c);

            return;
        }

        if (c == 0x1B) {
            at = At.ESCAPE;
            middle = 0;

            return;
        }

        if (c == 0x18 || c == 0x1A) { // given up
            at = At.TEXT;

            return;
        }

        if (c < 0x20) { // even in the middle of a sequence
            control(c);

            return;
        }

        if (c == 0x7F) {
            return;
        }

        switch (at) {
            case TEXT -> put(c);
            case ESCAPE, SHORT -> escape(c);
            default -> csi(c);
        }
    }

    private void control(int c) {
        switch (c) {
            case 7 -> host.bell();
            case 8 -> {
                x = Math.max(0, x - 1);
                full = false;
            }
            case 9 -> tab(1);
            case 10, 11, 12 -> down();
            case 13 -> {
                x = 0;
                full = false;
            }
            case 14 -> set = 1;
            case 15 -> set = 0;
            default -> {
            }
        }
    }

    private void tab(int n) {
        for (; n > 0 && x < width - 1; n--) {
            do {
                x++;
            } while (x < width - 1 && !tabs[x]);
        }

        if (n < 0) {
            full = false;
        }

        for (; n < 0 && x > 0; n++) {
            do {
                x--;
            } while (x > 0 && !tabs[x]);
        }
    }

    private void escape(int c) {
        if (c < 0x30) { // " #()*+..."
            middle = (char) c;
            at = At.SHORT;

            return;
        }
        At before = at;
        at = At.TEXT;

        if (before == At.SHORT) {
            if (middle >= '(' && middle <= '+') {
                drawing[middle - '('] = c == '0';
            } else if (middle == '#' && c == '8') { // to adjust a screen of glass
                for (Row row : rows) {
                    Arrays.fill(row.text, 'E');
                    Arrays.fill(row.look, PLAIN);
                    row.marks = null;
                    row.wrapped = false;
                }
                go(0, 0);
            }

            return;
        }

        switch (c) {
            case '[' -> {
                at = At.CSI;
                count = 0;
                prefix = middle = 0;
                Arrays.fill(parameters, -1);
                Arrays.fill(joined, false);
            }
            case ']', 'P', 'X', '^', '_' -> {
                at = At.STRING;
                kind = (char) c;
                string.setLength(0);
            }
            case '7' -> save();
            case '8' -> restore();
            case 'D' -> down();
            case 'E' -> {
                x = 0;
                down();
            }
            case 'H' -> tabs[x] = true;
            case 'M' -> up();
            case 'Z' -> host.reply("\u001b[?62;22c");
            case 'c' -> reset();
            case '=' -> keypad = true;
            case '>' -> keypad = false;
            case 'n' -> set = 2;
            case 'o' -> set = 3;
            default -> {
            }
        }
    }

    /** Until ST, or the bell for the titles. */
    private void string(int c) {
        if (at == At.STRING_END) {
            at = At.TEXT;

            if (c == '\\') {
                told();
            } else {
                at = At.ESCAPE;
                middle = 0;
                read(c);
            }
        } else if (c == 0x1B) {
            at = At.STRING_END;
        } else if (c == 7 && kind == ']') {
            at = At.TEXT;
            told();
        } else if (c == 0x18 || c == 0x1A) {
            at = At.TEXT;
        } else if (string.length() < MOST_TEXT) {
            string.appendCodePoint(c);
        }
    }

    private void told() {
        String text = string.toString();
        int cut = text.indexOf(';');

        if (kind != ']' || cut < 0) {
            return;
        }
        String about = text.substring(0, cut), what = text.substring(cut + 1);

        switch (about) {
            case "0", "2" -> host.title(what.replaceAll("\\p{Cntrl}", ""));
            case "10", "11" -> { // asked by programs that want to know whether it is dark. The clipboard (52) is not given to them
                if (what.equals("?")) {
                    host.reply("\u001b]" + about + ";rgb:" + (about.equals("10") ? "e6e6/f1f1/eded" : "0d0d/1616/1414") + "\u001b\\");
                }
            }
            default -> {
            }
        }
    }

    private void csi(int c) {
        if (c >= '0' && c <= '9') {
            count = Math.max(count, 1);

            if (count <= MOST_PARAMETERS) {
                int value = Math.max(0, parameters[count - 1]);
                parameters[count - 1] = Math.min(99_999, value * 10 + c - '0');
            }
        } else if (c == ';' || c == ':') {
            count = Math.max(count, 1) + 1;

            if (count <= MOST_PARAMETERS) {
                joined[count - 1] = c == ':';
            }
        } else if (c >= '<' && c <= '?') {
            prefix = (char) c;
        } else if (c < 0x30) {
            middle = (char) c;
        } else {
            at = At.TEXT;
            count = Math.min(count, MOST_PARAMETERS);

            if (c < 0x7F) {
                run((char) c);
            }
        }
    }

    /** The one at this place, or what is meant when it is left out. */
    private int parameter(int i, int otherwise) {
        return i < count && parameters[i] >= 0 ? parameters[i] : otherwise;
    }

    /** How many times: never none. */
    private int times() {
        return Math.max(1, parameter(0, 1));
    }

    private long paper() {
        return DEFAULT | look & INK << 25;
    }

    private void run(char c) {
        if (middle == ' ' && c == 'q') {
            shape = parameter(0, 1);

            return;
        }

        if (middle == '!' && c == 'p') {
            soften();

            return;
        }

        if (middle == '$' && c == 'p') {
            host.reply("\u001b[" + (prefix == 0 ? "" : prefix) + parameter(0, 0) + ";" + (prefix == '?' ? mode(parameter(0, 0)) : 0) + "$y");

            return;
        }

        if (middle != 0) {
            return;
        }

        if (prefix == '?') {
            switch (c) {
                case 'h', 'l' -> {
                    for (int i = 0; i < count; i++) {
                        set(parameter(i, 0), c == 'h');
                    }
                }
                case 'J' -> erase(parameter(0, 0));
                case 'K' -> eraseLine(parameter(0, 0));
                case 'n' -> {
                    if (parameter(0, 0) == 6) {
                        host.reply("\u001b[?" + (y + 1 - (origin ? top : 0)) + ";" + (x + 1) + "R");
                    }
                }
                default -> {
                }
            }

            return;
        }

        if (prefix == '>') {
            if (c == 'c') {
                host.reply("\u001b[>0;276;0c");
            } else if (c == 'q') {
                host.reply("\u001bP>|Portolan\u001b\\");
            }

            return;
        }

        if (prefix != 0) {
            return;
        }

        switch (c) {
            case '@' -> {
                rows[y].shift(x, times(), paper());
                full = false;
            }
            case 'A' -> move(x, Math.max(y - times(), y >= top ? top : 0));
            case 'B', 'e' -> move(x, Math.min(y + times(), y < bottom ? bottom - 1 : height - 1));
            case 'C', 'a' -> move(x + times(), y);
            case 'D' -> move(x - times(), y);
            case 'E' -> move(0, Math.min(y + times(), y < bottom ? bottom - 1 : height - 1));
            case 'F' -> move(0, Math.max(y - times(), y >= top ? top : 0));
            case 'G', '`' -> move(times() - 1, y);
            case 'H', 'f' -> go(Math.max(1, parameter(1, 1)) - 1, times() - 1);
            case 'I' -> tab(times());
            case 'J' -> erase(parameter(0, 0));
            case 'K' -> eraseLine(parameter(0, 0));
            case 'L' -> {
                if (y >= top && y < bottom) {
                    lower(y, times());
                    x = 0;
                    full = false;
                }
            }
            case 'M' -> {
                if (y >= top && y < bottom) {
                    raise(y, times(), false);
                    x = 0;
                    full = false;
                }
            }
            case 'P' -> {
                rows[y].shift(x, -times(), paper());
                full = false;
            }
            case 'S' -> raise(top, times(), true);
            case 'T' -> lower(top, times());
            case 'X' -> {
                rows[y].clear(x, x + times(), paper());
                full = false;
            }
            case 'Z' -> tab(-times());
            case 'b' -> {
                for (int i = Math.min(times(), width * height); i > 0; i--) {
                    put(last);
                }
            }
            case 'c' -> host.reply("\u001b[?62;22c");
            case 'd' -> go(x, times() - 1);
            case 'g' -> {
                if (parameter(0, 0) == 0) {
                    tabs[x] = false;
                } else if (parameter(0, 0) == 3) {
                    Arrays.fill(tabs, false);
                }
            }
            case 'h', 'l' -> {
                for (int i = 0; i < count; i++) {
                    if (parameter(i, 0) == 4) {
                        insert = c == 'h';
                    }
                }
            }
            case 'm' -> dress();
            case 'n' -> {
                if (parameter(0, 0) == 5) {
                    host.reply("\u001b[0n");
                } else if (parameter(0, 0) == 6) {
                    host.reply("\u001b[" + (y + 1 - (origin ? top : 0)) + ";" + (x + 1) + "R");
                }
            }
            case 'r' -> {
                int from = times() - 1, to = Math.min(height, Math.max(1, parameter(1, height)));

                if (from < to - 1) {
                    top = from;
                    bottom = to;
                    go(0, 0);
                }
            }
            case 's' -> save();
            case 't' -> {
                if (parameter(0, 0) == 18) {
                    host.reply("\u001b[8;" + height + ";" + width + "t");
                }
            }
            case 'u' -> restore();
            default -> {
            }
        }
    }

    // Modes

    private void set(int mode, boolean on) {
        switch (mode) {
            case 1 -> arrows = on;
            case 5 -> reversed = on;
            case 6 -> {
                origin = on;
                go(0, 0);
            }
            case 7 -> {
                wrap = on;
                full = false;
            }
            case 25 -> cursor = on;
            case 47, 1047 -> change(on, false);
            case 1048 -> {
                if (on) {
                    save();
                } else {
                    restore();
                }
            }
            case 1049 -> change(on, true);
            case 1000, 1002, 1003 -> mouse = on ? mode : 0;
            case 1004 -> focus = on;
            case 1006 -> precise = on;
            case 2004 -> brackets = on;
            default -> {
            }
        }
    }

    /** 1 when it is on, 2 when it is off, 0 when it is not known here. */
    private int mode(int mode) {
        Boolean on = switch (mode) {
            case 1 -> arrows;
            case 5 -> reversed;
            case 6 -> origin;
            case 7 -> wrap;
            case 25 -> cursor;
            case 47, 1047, 1049 -> whole();
            case 1000, 1002, 1003 -> mouse == mode;
            case 1004 -> focus;
            case 1006 -> precise;
            case 2004 -> brackets;
            default -> null;
        };

        return on == null ? 0 : on ? 1 : 2;
    }

    private void change(boolean toOther, boolean cursorToo) {
        if (toOther == whole()) {
            if (!toOther && cursorToo) { // some programs leave twice
                restore();
            }

            return;
        }

        if (toOther) {
            if (cursorToo) {
                save();
            } else {
                mainSaved.x = x;
                mainSaved.y = y;
            }
            rows = other;

            for (Row row : rows) {
                row.clear(0, width, paper());
                row.wrapped = false;
            }
        } else {
            rows = main;

            if (cursorToo) {
                restore();
            }
        }
        full = false;
    }

    private void save() {
        Saved to = whole() ? otherSaved : mainSaved;
        to.x = x;
        to.y = y;
        to.look = look;
        to.origin = origin;
        to.full = full;
        to.set = set;
        System.arraycopy(drawing, 0, to.drawing, 0, 4);
    }

    private void restore() {
        Saved from = whole() ? otherSaved : mainSaved;
        x = Math.min(from.x, width - 1);
        y = Math.min(from.y, height - 1);
        look = from.look;
        origin = from.origin;
        full = from.full;
        set = from.set;
        System.arraycopy(from.drawing, 0, drawing, 0, 4);
    }

    /** What a program may have left behind, without touching what is shown. */
    private void soften() {
        cursor = true;
        arrows = keypad = insert = origin = false;
        wrap = true;
        top = 0;
        bottom = height;
        look = PLAIN;
        set = 0;
        Arrays.fill(drawing, false);

        if (whole()) {
            otherSaved = new Saved();
        } else {
            mainSaved = new Saved();
        }
    }

    private void reset() {
        rows = main;
        soften();
        mainSaved = new Saved();
        otherSaved = new Saved();
        brackets = focus = precise = reversed = false;
        mouse = 0;
        shape = 1;
        tabs = everyEighth(width);
        erase(2);
        go(0, 0);
    }

    // Moving

    private void move(int toX, int toY) {
        x = Math.max(0, Math.min(width - 1, toX));
        y = Math.max(0, Math.min(height - 1, toY));
        full = false;
    }

    /** From the top of what scrolls, when a program asked for it. */
    private void go(int toX, int toY) {
        if (origin) {
            move(toX, Math.min(bottom - 1, top + toY));
        } else {
            move(toX, toY);
        }
    }

    private void down() {
        full = false;

        if (y == bottom - 1) {
            raise(top, 1, true);
        } else if (y < height - 1) {
            y++;
        }
    }

    private void up() {
        full = false;

        if (y == top) {
            lower(top, 1);
        } else if (y > 0) {
            y--;
        }
    }

    /** What is below this line goes up. The first ones are remembered when they leave by the top of the main screen. */
    private void raise(int from, int n, boolean remember) {
        n = Math.min(n, bottom - from);

        for (int i = 0; i < n; i++) {
            Row gone = rows[from];

            if (remember && from == 0 && !whole()) {
                history.add(gone);

                if (history.size() > HISTORY + 500) { // not one by one: each time costs the same
                    history.subList(0, history.size() - HISTORY).clear();
                }
            }
            System.arraycopy(rows, from + 1, rows, from, bottom - from - 1);
            rows[bottom - 1] = new Row(width, paper());
        }
    }

    private void lower(int from, int n) {
        n = Math.min(n, bottom - from);

        for (int i = 0; i < n; i++) {
            System.arraycopy(rows, from, rows, from + 1, bottom - from - 1);
            rows[from] = new Row(width, paper());
        }
    }

    private void erase(int what) {
        switch (what) {
            case 0 -> {
                eraseLine(0);

                for (int i = y + 1; i < height; i++) {
                    rows[i].clear(0, width, paper());
                    rows[i].wrapped = false;
                }
            }
            case 1 -> {
                for (int i = 0; i < y; i++) {
                    rows[i].clear(0, width, paper());
                    rows[i].wrapped = false;
                }
                eraseLine(1);
            }
            case 2 -> {
                for (Row row : rows) {
                    row.clear(0, width, paper());
                    row.wrapped = false;
                }
            }
            case 3 -> history.clear();
            default -> {
            }
        }
        full = false;
    }

    private void eraseLine(int what) {
        Row row = rows[y];
        row.clear(what == 0 ? x : 0, what == 1 ? x + 1 : width, paper());

        if (what != 1) {
            row.wrapped = false;
        }
        full = false;
    }

    // Writing

    private static final String LINES = "◆▒␉␌␍␊°±␤␋┘┐┌└┼⎺⎻─⎼⎽├┤┴┬│≤≥π≠£·"; // for ` to ~

    private void put(int c) {
        if (set < 4 && drawing[set] && c >= '`' && c <= '~') {
            c = LINES.charAt(c - '`');
        }

        if (set > 1) { // for one letter only
            set = 0;
        }
        int size = size(c);

        if (size == 0) {
            int on = full ? x : x - 1;

            if (on > 0 && rows[y].text[on] == CONTINUED) {
                on--;
            }

            if (on >= 0 && rows[y].text[on] != 0) {
                Row row = rows[y];
                row.marks = row.marks == null ? new String[width] : row.marks;
                String before = row.marks[on] == null ? "" : row.marks[on];

                if (before.length() < 16) {
                    row.marks[on] = before + new String(Character.toChars(c));
                }
            }

            return;
        }

        if (wrap && (full || x + size > width)) {
            rows[y].wrapped = true;
            x = 0;
            down();
        }
        x = Math.min(x, width - size);
        Row row = rows[y];

        if (insert) {
            row.shift(x, size, paper());
        }
        // Half of a wide character left alone would be drawn over its neighbour.
        if (row.text[x] == CONTINUED && x > 0) {
            row.clear(x - 1, x, row.look[x - 1]);
        }

        if (x + size < width && row.text[x + size] == CONTINUED) {
            row.clear(x + size, x + size + 1, row.look[x + size]);
        }
        row.text[x] = c;
        row.look[x] = look;

        if (row.marks != null) {
            row.marks[x] = null;
        }

        if (size == 2) {
            row.text[x + 1] = CONTINUED;
            row.look[x + 1] = look;
        }
        last = c;
        x += size;

        if (x >= width) {
            x = width - 1;
            full = wrap;
        }
    }

    private void dress() {
        if (count == 0) {
            look = PLAIN;
        }

        for (int i = 0; i < count; i++) {
            int one = parameter(i, 0);

            switch (one) {
                case 0 -> look = PLAIN;
                case 1 -> look |= BOLD;
                case 2 -> look |= DIM;
                case 3 -> look |= ITALIC;
                case 4 -> {
                    look |= UNDERLINE;

                    if (i + 1 < count && joined[i + 1]) { // its shape: none at all, or one that is drawn straight here
                        if (parameter(++i, 1) == 0) {
                            look &= ~UNDERLINE;
                        }
                    }
                }
                case 7 -> look |= INVERSE;
                case 8 -> look |= HIDDEN;
                case 9 -> look |= STRUCK;
                case 21 -> look |= UNDERLINE;
                case 22 -> look &= ~(BOLD | DIM);
                case 23 -> look &= ~ITALIC;
                case 24 -> look &= ~UNDERLINE;
                case 27 -> look &= ~INVERSE;
                case 28 -> look &= ~HIDDEN;
                case 29 -> look &= ~STRUCK;
                case 38, 48, 58 -> i = colour(one, i);
                case 39 -> look = look & ~INK | DEFAULT;
                case 49 -> look = look & ~(INK << 25) | (long) DEFAULT << 25;
                default -> {
                    if (one >= 30 && one <= 37) {
                        look = look & ~INK | one - 30;
                    } else if (one >= 90 && one <= 97) {
                        look = look & ~INK | one - 82;
                    } else if (one >= 40 && one <= 47) {
                        look = look & ~(INK << 25) | (long) (one - 40) << 25;
                    } else if (one >= 100 && one <= 107) {
                        look = look & ~(INK << 25) | (long) (one - 92) << 25;
                    }
                }
            }

            while (i + 1 < count && joined[i + 1]) { // what goes with it and is not known
                i++;
            }
        }
    }

    /** 38;5;n or 38;2;r;g;b, or the same with colons, where an empty place may come before the red. */
    private int colour(int which, int i) {
        int way = parameter(i + 1, 0), value, end;
        boolean colons = i + 1 < count && joined[i + 1];

        if (way == 5) {
            value = Math.min(255, parameter(i + 2, 0));
            end = i + 2;
        } else if (way == 2) {
            int first = i + 2;

            if (colons) {
                int last = i + 1;

                while (last + 1 < count && joined[last + 1]) {
                    last++;
                }
                first = last - i >= 5 ? i + 3 : i + 2;
            }
            value = WIDE | Math.min(255, parameter(first, 0)) << 16 | Math.min(255, parameter(first + 1, 0)) << 8 | Math.min(255, parameter(first + 2, 0));
            end = first + 2;
        } else {
            return i + 1;
        }

        if (which == 38) {
            look = look & ~INK | value;
        } else if (which == 48) {
            look = look & ~(INK << 25) | (long) value << 25;
        }

        return end;
    }

    // How wide a character is

    private static final int[] TWO = {0x1100, 0x115F, 0x231A, 0x231B, 0x2329, 0x232A, 0x23E9, 0x23EC, 0x23F0, 0x23F0, 0x23F3, 0x23F3, 0x25FD, 0x25FE, 0x2614, 0x2615,
            0x2648, 0x2653, 0x267F, 0x267F, 0x2693, 0x2693, 0x26A1, 0x26A1, 0x26AA, 0x26AB, 0x26BD, 0x26BE, 0x26C4, 0x26C5, 0x26CE, 0x26CE, 0x26D4, 0x26D4, 0x26EA, 0x26EA,
            0x26F2, 0x26F3, 0x26F5, 0x26F5, 0x26FA, 0x26FA, 0x26FD, 0x26FD, 0x2705, 0x2705, 0x270A, 0x270B, 0x2728, 0x2728, 0x274C, 0x274C, 0x274E, 0x274E, 0x2753, 0x2755,
            0x2757, 0x2757, 0x2795, 0x2797, 0x27B0, 0x27B0, 0x27BF, 0x27BF, 0x2B1B, 0x2B1C, 0x2B50, 0x2B50, 0x2B55, 0x2B55, 0x2E80, 0x303E, 0x3041, 0x33FF, 0x3400, 0x4DBF,
            0x4E00, 0xA4CF, 0xA960, 0xA97F, 0xAC00, 0xD7A3, 0xF900, 0xFAFF, 0xFE30, 0xFE6F, 0xFF01, 0xFF60, 0xFFE0, 0xFFE6, 0x16FE0, 0x18CFF, 0x1AFF0, 0x1B2FF,
            0x1F004, 0x1F004, 0x1F0CF, 0x1F0CF, 0x1F18E, 0x1F18E, 0x1F191, 0x1F19A, 0x1F200, 0x1F320, 0x1F32D, 0x1F335, 0x1F337, 0x1F37C, 0x1F37E, 0x1F393, 0x1F3A0, 0x1F3CA,
            0x1F3CF, 0x1F3D3, 0x1F3E0, 0x1F3F0, 0x1F3F4, 0x1F3F4, 0x1F3F8, 0x1F43E, 0x1F440, 0x1F440, 0x1F442, 0x1F4FC, 0x1F4FF, 0x1F53D, 0x1F54B, 0x1F54E, 0x1F550, 0x1F567,
            0x1F57A, 0x1F57A, 0x1F595, 0x1F596, 0x1F5A4, 0x1F5A4, 0x1F5FB, 0x1F64F, 0x1F680, 0x1F6C5, 0x1F6CC, 0x1F6CC, 0x1F6D0, 0x1F6D2, 0x1F6D5, 0x1F6D7, 0x1F6DC, 0x1F6DF,
            0x1F6EB, 0x1F6EC, 0x1F6F4, 0x1F6FC, 0x1F7E0, 0x1F7EB, 0x1F7F0, 0x1F7F0, 0x1F90C, 0x1F93A, 0x1F93C, 0x1F945, 0x1F947, 0x1F9FF, 0x1FA70, 0x1FAFF, 0x20000, 0x3FFFD};

    static int size(int c) {
        if (c < 0x300) {
            return 1;
        }
        int type = Character.getType(c);

        if (type == Character.NON_SPACING_MARK || type == Character.ENCLOSING_MARK || type == Character.FORMAT || c >= 0x1160 && c <= 0x11FF) {
            return 0;
        }
        int low = 0, high = TWO.length / 2 - 1;

        while (low <= high) {
            int middle = (low + high) / 2;

            if (c < TWO[2 * middle]) {
                high = middle - 1;
            } else if (c > TWO[2 * middle + 1]) {
                low = middle + 1;
            } else {
                return 2;
            }
        }

        return 1;
    }
}
