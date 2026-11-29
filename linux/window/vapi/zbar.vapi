// The part of zbar the window uses: the codes in a grey picture.
[CCode (cheader_filename = "zbar.h", lower_case_cprefix = "zbar_")]
namespace ZBar {
    [CCode (cname = "zbar_symbol_type_t", cprefix = "ZBAR_", has_type_id = false)]
    public enum SymbolType {
        NONE,
        QRCODE
    }

    [CCode (cname = "zbar_config_t", cprefix = "ZBAR_CFG_", has_type_id = false)]
    public enum Config {
        ENABLE
    }

    [CCode (cname = "zbar_fourcc")]
    public ulong fourcc (char a, char b, char c, char d);

    [Compact]
    [CCode (cname = "zbar_symbol_t", free_function = "")]
    public class Symbol {
        [CCode (cname = "zbar_symbol_next")]
        public unowned Symbol? next ();
        [CCode (cname = "zbar_symbol_get_data")]
        public unowned string? get_data ();
    }

    [Compact]
    [CCode (cname = "zbar_image_t", free_function = "zbar_image_destroy")]
    public class Image {
        [CCode (cname = "zbar_image_create")]
        public Image ();
        [CCode (cname = "zbar_image_set_format")]
        public void set_format (ulong format);
        [CCode (cname = "zbar_image_set_size")]
        public void set_size (uint width, uint height);
        [CCode (cname = "zbar_image_set_data")]
        public void set_data ([CCode (array_length_type = "unsigned long")] uint8[] data, void* cleanup);
        [CCode (cname = "zbar_image_first_symbol")]
        public unowned Symbol? first_symbol ();
    }

    [Compact]
    [CCode (cname = "zbar_image_scanner_t", free_function = "zbar_image_scanner_destroy")]
    public class ImageScanner {
        [CCode (cname = "zbar_image_scanner_create")]
        public ImageScanner ();
        [CCode (cname = "zbar_image_scanner_set_config")]
        public int set_config (SymbolType symbology, Config config, int value);
        [CCode (cname = "zbar_scan_image")]
        public int scan_image (Image image);
    }
}
