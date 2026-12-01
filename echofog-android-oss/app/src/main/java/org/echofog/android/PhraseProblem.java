package org.echofog.android;

/** What the binding's phrase check says is wrong. */
final class PhraseProblem {
    enum Kind { NONE, COUNT, WORD, CHECKSUM, OTHER }

    final Kind kind;
    final int number;

    private PhraseProblem(Kind kind, int number) {
        this.kind = kind;
        this.number = number;
    }

    static PhraseProblem of(String code) {
        return new PhraseProblem(Kind.OTHER, 0);
    }
}
