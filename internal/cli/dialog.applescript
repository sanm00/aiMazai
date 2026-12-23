on run argv
    set sessionName to item 1 of argv
    set projectName to item 2 of argv
    if sessionName starts with "一次性请求 " then
        set scopeText to sessionName & return & "仅允许本次提问和引用回复，下次提问需重新确认。"
    else
        set scopeText to "会话：" & sessionName & return & "允许此会话提问并接收引用回复，直到手动撤销或马仔服务退出。"
    end if
    set details to "当前目录：" & projectName & return & return & scopeText
    try
        set choice to display dialog details with title "AI 马仔 · 允许远程交互？" buttons {"拒绝", "允许"} default button "拒绝" cancel button "拒绝" giving up after 60
        if gave up of choice then return "expired"
        if button returned of choice is "允许" then return "approved"
    on error number -128
        return "denied"
    end try
    return "denied"
end run
