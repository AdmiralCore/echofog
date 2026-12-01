package org.echofog.android;

import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** What the binding's phrase check says is wrong (mobile.CheckPhrase). */
final class PhraseProblem {
    enum Kind { NONE, COUNT, WORD, CHECKSUM, OTHER }

    private static final Pattern NUMBERED = Pattern.compile("(count|word):([0-9]{1,4})");

    final Kind kind;
    /** How many words there are, or which one is not in the list. */
    final int number;

    private PhraseProblem(Kind kind, int number) {
        this.kind = kind;
        this.number = number;
    }

    /** A code this host does not know is a problem too. */
    static PhraseProblem of(String code) {
        if ("".equals(code)) {
            return new PhraseProblem(Kind.NONE, 0);
        }
        if ("checksum".equals(code)) {
            return new PhraseProblem(Kind.CHECKSUM, 0);
        }
        Matcher m = NUMBERED.matcher(code == null ? "" : code);
        if (!m.matches()) {
            return new PhraseProblem(Kind.OTHER, 0);
        }
        Kind kind = "count".equals(m.group(1)) ? Kind.COUNT : Kind.WORD;
        return new PhraseProblem(kind, Integer.parseInt(m.group(2)));
    }
}
