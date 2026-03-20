param(
    [string]$Prefix = "http://127.0.0.1:18080/"
)

$listener = [System.Net.HttpListener]::new()
$listener.Prefixes.Add($Prefix)
$listener.Start()

try {
    while ($listener.IsListening) {
        $context = $listener.GetContext()
        $request = $context.Request
        $response = $context.Response

        try {
            $scheduledAt = (Get-Date).ToUniversalTime().AddMinutes(10).ToString("o")
            $payload = @{
                choices = @(
                    @{
                        message = @{
                            role    = "assistant"
                            content = (@{
                                title              = "Auto post"
                                body               = "Noi dung mau tu mock agent. Ban co the thay brief va doi sang agent that sau."
                                image_urls         = @()
                                target_channel_ids = @("all")
                                scheduled_at       = $scheduledAt
                                metadata           = @{
                                    source = "mock-agent"
                                }
                            } | ConvertTo-Json -Compress)
                        }
                    }
                )
            } | ConvertTo-Json -Depth 8 -Compress

            $buffer = [System.Text.Encoding]::UTF8.GetBytes($payload)
            $response.StatusCode = 200
            $response.ContentType = "application/json"
            $response.ContentEncoding = [System.Text.Encoding]::UTF8
            $response.OutputStream.Write($buffer, 0, $buffer.Length)
        }
        finally {
            $response.OutputStream.Close()
        }
    }
}
finally {
    if ($listener.IsListening) {
        $listener.Stop()
    }
    $listener.Close()
}
