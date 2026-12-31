package platform

// Box 是图里找到的一处，按整张图的比例算：左上角是 0,0，右下角是 1,1。
type Box struct{ X, Y, W, H float64 }

// Sight 是在一张图里看到的人脸、上半身和全身。
type Sight struct{ Faces, Upper, Full []Box }
