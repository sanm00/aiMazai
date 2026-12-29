on run argv
    set details to "会话 " & (item 1 of argv) & return & "目录 " & (item 2 of argv) & return & "渠道 " & (item 3 of argv) & return & "有效期 " & (item 4 of argv) & "，预计到期 " & (item 5 of argv) & return & return & "授权期内，同一会话和目录再次请求发送给本人或完成通知时将免弹窗。本地继续聊天或空闲超时会停止转发，保留授权。引用最新消息可在原会话执行指令，后续远程回答会自动发送。指令可能发往云端并操作本机。用 mazai disconnect 撤销授权，已提交任务仍可能执行。"
    try
        set choice to display dialog details with title "AI 马仔 · 允许远程连接？" buttons {"拒绝", "允许"} default button "拒绝" cancel button "拒绝" giving up after 60
        if gave up of choice then return "expired"
        if button returned of choice is "允许" then return "approved"
    on error number -128
        return "denied"
    end try
    return "denied"
end run
