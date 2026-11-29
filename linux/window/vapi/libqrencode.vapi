// The part of libqrencode the window uses: one code for a piece of text.
[CCode (cheader_filename = "qrencode.h", lower_case_cprefix = "QRcode_")]
namespace QREncode {
    [CCode (cname = "QRecLevel", cprefix = "QR_ECLEVEL_", has_type_id = false)]
    public enum EcLevel {
        L,
        M,
        Q,
        H
    }

    [CCode (cname = "QRencodeMode", cprefix = "QR_MODE_", has_type_id = false)]
    public enum Mode {
        NUL,
        NUM,
        AN,
        [CCode (cname = "QR_MODE_8")]
        B8,
        KANJI
    }

    [Compact]
    [CCode (cname = "QRcode", free_function = "QRcode_free")]
    public class Code {
        public int version;
        public int width;
        [CCode (array_length = false)]
        public uint8[] data;
    }

    [CCode (cname = "QRcode_encodeString")]
    public Code? encode_string (string text, int version, EcLevel level, Mode hint, bool casesensitive);
}
