import java.io.IOException;
import java.nio.charset.StandardCharsets;

public class WordCount {
    public static void main(String[] args) throws IOException {
        String text = new String(System.in.readAllBytes(), StandardCharsets.UTF_8).strip();
        int count = text.isEmpty() ? 0 : text.split("\\s+").length;
        System.out.printf("{\"words\":%d}%n", count);
    }
}
