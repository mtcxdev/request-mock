package mock

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validConfig = `routes:
  - method: GET
    path: /health
    response:
      body: {ok: true}
`

func TestConfigDefaults(t *testing.T){
	c,err:=Parse([]byte(validConfig),false);if err!=nil{t.Fatal(err)}
	if c.Server.Host!="127.0.0.1"||c.Server.Port!=8080||c.Routes[0].Response.Status!=200||!c.Loopback(){t.Fatalf("unexpected defaults: %+v",c)}
}
func TestConfigJSON(t *testing.T){
	c,err:=Parse([]byte(`{"routes":[{"method":"post","path":"/items","response":{"status":201,"body":{"id":1}}}]}`),true)
	if err!=nil||c.Routes[0].Method!="POST"{t.Fatalf("%+v %v",c,err)}
}
func TestInvalidConfigurations(t *testing.T){
	tests:=map[string]string{
		"empty":"",
		"empty routes":"routes: []",
		"unknown root":"unexpected: true\n"+validConfig,
		"unknown server":"server: {invalid: true}\n"+validConfig,
		"unknown route":"routes: [{method: GET, path: /, nonsense: true}]",
		"unknown response":"routes: [{method: GET, path: /, response: {invalid: true}}]",
		"unknown match":"routes: [{method: GET, path: /, match: {invalid: true}}]",
		"duplicate root":validConfig+"\nroutes: []",
		"duplicate nested":"routes: [{method: GET, method: POST, path: /}]",
		"duplicate body":"routes: [{method: GET, path: /, response: {body: {a: 1, a: 2}}}]",
		"multiple docs":validConfig+"\n---\n"+validConfig,
		"anchor":"routes: [&r {method: GET, path: /}, *r]",
		"complex key":"routes: [{method: GET, path: /, response: {body: {? [a,b]: c}}}]",
		"nonstring key":"routes: [{method: GET, path: /, response: {body: {1: x}}}]",
		"invalid port low":"server: {port: -1}\n"+validConfig,
		"invalid port high":"server: {port: 65536}\n"+validConfig,
		"invalid host":"server: {host: example.com}\n"+validConfig,
		"invalid cors":"server: {cors: ['file:///tmp']}\n"+validConfig,
		"cors path":"server: {cors: ['https://example.com/a']}\n"+validConfig,
		"unsupported method":"routes: [{method: CONNECT, path: /}]",
		"missing method":"routes: [{path: /}]",
		"missing path":"routes: [{method: GET}]",
		"status below range":"routes: [{method: GET, path: /, response: {status: 199}}]",
		"status above range":"routes: [{method: GET, path: /, response: {status: 600}}]",
		"invalid delay":"routes: [{method: GET, path: /, response: {delay: soon}}]",
		"negative delay":"routes: [{method: GET, path: /, response: {delay: -1s}}]",
		"excess delay":"routes: [{method: GET, path: /, response: {delay: 11s}}]",
		"two bodies":"routes: [{method: GET, path: /, response: {body: 1, text: hello}}]",
		"response framing":"routes: [{method: GET, path: /, response: {headers: {Content-Length: '20'}}}]",
		"response cors override":"routes: [{method: GET, path: /, response: {headers: {Access-Control-Allow-Origin: '*'}}}]",
		"duplicate header case":"routes: [{method: GET, path: /, match: {headers: {X-Test: a, x-test: b}}}]",
		"header newline":`routes: [{method: GET, path: /, response: {headers: {X-Test: "a\nb"}}}]`,
		"empty query key":"routes: [{method: GET, path: /, match: {query: {'': a}}}]",
	}
	for name,input:=range tests{t.Run(name,func(t *testing.T){if _,err:=Parse([]byte(input),false);err==nil{t.Fatal("accepted invalid configuration")}})}
}
func TestJSONStrict(t *testing.T){
	for name,input:=range map[string]string{
		"yaml as json":validConfig,
		"duplicate":`{"routes":[],"routes":[{"method":"GET","path":"/"}]}`,
		"unknown":`{"routes":[{"method":"GET","path":"/","extra":1}]}`,
		"trailing":`{"routes":[{"method":"GET","path":"/"}]} {}`,
		"comment":`{"routes":[{"method":"GET","path":"/"}]} #comment`,
	}{t.Run(name,func(t *testing.T){if _,err:=Parse([]byte(input),true);err==nil{t.Fatal("accepted invalid JSON")}})}
}
func TestPathValidation(t *testing.T){
	for _,path:=range []string{"/","/users","/users/:id","/:id/:name","/v1/items-2","/a_b","/hello/world"}{t.Run("valid "+path,func(t *testing.T){if !validPath(path){t.Fatal("rejected")}})}
	for _,path:=range []string{"","users","//","/a/","/a//b","/a?x=1","/a#x","/a%20b","/a\\b","/a/../b","/a/./b","/:","/:bad-name","/:a/:a","/a:b","/a b","/a\nb","/"+strings.Repeat("x",1025)}{t.Run("invalid "+path,func(t *testing.T){if validPath(path){t.Fatal("accepted")}})}
}
func TestHeaderValidation(t *testing.T){
	for _,name:=range []string{"Content-Length","transfer-encoding","connection","Upgrade","Trailer","Keep-Alive","Proxy-Connection","TE","access-control-allow-origin","Bad Name","X\nInjected"}{t.Run(name,func(t *testing.T){if validHeader(name,"test",true){t.Fatal("accepted")}})}
	if !validHeader("X-Test","ok",true)||!validHeader("Authorization","Bearer test",false){t.Fatal("normal headers rejected")}
}
func TestLimits(t *testing.T){
	t.Run("file bytes",func(t *testing.T){if _,err:=Parse([]byte(strings.Repeat("x",MaxConfig+1)),false);err==nil{t.Fatal("too large accepted")}})
	t.Run("depth",func(t *testing.T){data:="routes: [{method: GET, path: /, response: {body: "+strings.Repeat("[",60)+"1"+strings.Repeat("]",60)+"}}]";if _,err:=Parse([]byte(data),false);err==nil{t.Fatal("deep input accepted")}})
	t.Run("routes",func(t *testing.T){c:=Config{};for i:=0;i<257;i++{c.Routes=append(c.Routes,Route{Method:"GET",Path:fmt.Sprintf("/%d",i)})};if c.Validate()==nil{t.Fatal("route count accepted")}})
	t.Run("cors count",func(t *testing.T){c:=Config{Server:ServerConfig{CORS:make([]string,33)},Routes:[]Route{{Method:"GET",Path:"/"}}};if c.Validate()==nil{t.Fatal("CORS count accepted")}})
	t.Run("response bytes",func(t *testing.T){c:=Config{Routes:[]Route{{Method:"GET",Path:"/",Response:Response{Body:strings.Repeat("a",MaxResponse+1)}}}};if c.Validate()==nil{t.Fatal("oversized response accepted")}})
}
func TestLoad(t *testing.T){
	dir:=t.TempDir()
	path:=filepath.Join(dir,"mock.yaml")
	if err:=os.WriteFile(path,[]byte(validConfig),0600);err!=nil{t.Fatal(err)}
	if _,err:=Load(path);err!=nil{t.Fatal(err)}
	if _,err:=Load(dir);err==nil{t.Fatal("directory accepted")}
	if _,err:=Load(filepath.Join(dir,"missing"));err==nil{t.Fatal("missing file accepted")}
}
